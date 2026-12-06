"""Fresh read-only execution checks; no local permission cache or control state."""
from __future__ import annotations

import asyncio
from collections.abc import Iterator
from contextlib import contextmanager
from contextvars import ContextVar
from dataclasses import dataclass
import json
import math
from typing import Protocol
import unicodedata
from urllib.error import HTTPError
from urllib.parse import urlsplit
from urllib.request import HTTPRedirectHandler, ProxyHandler, Request, build_opener

from google.protobuf.json_format import MessageToDict
from processing.v1 import processing_pb2


class ProcessingDenied(RuntimeError):
    def __init__(self): super().__init__("memory processing is not currently permitted")


class ProcessingUnavailable(RuntimeError):
    def __init__(self): super().__init__("memory processing authority is unavailable")


class ProcessingChecker(Protocol):
    async def check(self, tenant_ref: str, snapshot: processing_pb2.Snapshot | None) -> None: ...


def _valid_tenant(value: str) -> bool:
    return 0 < len(value.encode("utf-8")) <= 384 and not any(c.isspace() or unicodedata.category(c)=="Cc" for c in value)


@dataclass
class _Attempt:
    tenant: str
    snapshot: bytes | None
    checker: ProcessingChecker | None
    active: bool = True


_current: ContextVar[_Attempt | None] = ContextVar("memory_processing_attempt", default=None)


@contextmanager
def processing_scope(tenant: str, snapshot: processing_pb2.Snapshot | None, checker: ProcessingChecker | None) -> Iterator[None]:
    if not _valid_tenant(tenant) or snapshot is not None and snapshot.requester_ref != tenant:
        raise ProcessingDenied()
    attempt=_Attempt(tenant, snapshot.SerializeToString() if snapshot is not None else None, checker)
    token=_current.set(attempt)
    try: yield
    finally:
        # A child task may inherit ContextVar state but may not outlive the RPC.
        attempt.active=False
        _current.reset(token)


async def check_current_attempt() -> None:
    attempt=_current.get()
    if attempt is None or not attempt.active: raise ProcessingDenied()
    if attempt.checker is None: raise ProcessingUnavailable()
    task=asyncio.current_task()
    if task is not None and task.cancelling(): raise asyncio.CancelledError()
    snapshot=None if attempt.snapshot is None else processing_pb2.Snapshot.FromString(attempt.snapshot)
    try:
        result=await attempt.checker.check(attempt.tenant,snapshot)
        if result is not None: raise ProcessingUnavailable()
    except (ProcessingDenied, ProcessingUnavailable): raise
    except Exception: raise ProcessingUnavailable() from None
    if task is not None and task.cancelling(): raise asyncio.CancelledError()
    if not attempt.active or _current.get() is not attempt: raise ProcessingDenied()


class _NoRedirect(HTTPRedirectHandler):
    def redirect_request(self,*args,**kwargs):return None


class HTTPProcessingChecker:
    """Call only Core CheckProcessing; no redirects, retry or success cache."""
    def __init__(self, base_url: str, token: str, *, timeout: float=5):
        try:
            parsed=urlsplit(base_url); _ = parsed.port
            valid=parsed.scheme in ("http","https") and bool(parsed.hostname) and not parsed.username and not parsed.password and not parsed.query and not parsed.fragment
        except ValueError: valid=False
        if not valid: raise ValueError("MEMORY_WORKER_CORE_URL must be a fixed HTTP(S) base URL")
        if len(token.encode())<32 or any(c.isspace() or unicodedata.category(c)=="Cc" for c in token):
            raise ValueError("MEMORY_WORKER_PROCESSING_CHECKER_TOKEN must be at least 32 bytes without whitespace")
        if not math.isfinite(timeout) or timeout<=0:raise ValueError("MEMORY_WORKER_PROCESSING_CHECK_TIMEOUT must be positive and finite")
        self._url=base_url.rstrip('/')+'/memory.v1.MemoryCore/CheckProcessing'
        self._token=token
        self._timeout=timeout

    async def check(self, tenant_ref, snapshot):
        body={"tenantRef":tenant_ref,"purpose":"memory.consolidation"}
        if snapshot is not None:body['processing']=MessageToDict(snapshot)
        payload=json.dumps(body,separators=(',',':')).encode()
        # Copy before yielding; the background thread receives only immutable bytes.
        await asyncio.to_thread(self._post,payload)

    def _post(self, payload):
        request=Request(self._url,data=payload,method='POST',headers={"Content-Type":"application/json","Connect-Protocol-Version":"1","Authorization":"Bearer "+self._token})
        try:
            with build_opener(ProxyHandler({}),_NoRedirect()).open(request,timeout=self._timeout) as response:
                if response.status!=200:raise ProcessingUnavailable()
                body=response.read(4097)
                if len(body)>4096 or json.loads(body)!={}:raise ProcessingUnavailable()
        except HTTPError as error:
            # The only semantic denial is the expected Connect status/code pair;
            # never include remote text, URL or credentials in exceptions/logs.
            with error:
                body=error.read(4097)
            try:code=json.loads(body).get('code') if len(body)<=4096 else None
            except (ValueError,AttributeError):code=None
            if (error.code,code) in {(400,'failed_precondition'),(403,'permission_denied'),(401,'unauthenticated')}:
                raise ProcessingDenied() from None
            raise ProcessingUnavailable() from None
        except ProcessingUnavailable:raise
        except Exception:raise ProcessingUnavailable() from None
