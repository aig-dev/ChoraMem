"""Fresh read-only execution checks; no local permission cache or control state."""
from __future__ import annotations

import asyncio
from collections.abc import Callable, Iterator
from contextlib import contextmanager
from contextvars import ContextVar
from dataclasses import dataclass
import json
import math
import time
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
    async def check_attempt(self, tenant_ref: str, snapshot: processing_pb2.Snapshot | None, origin: str) -> None: ...


def _valid_tenant(value: str) -> bool:
    return 0 < len(value.encode("utf-8")) <= 384 and not any(c.isspace() or unicodedata.category(c)=="Cc" for c in value)


@dataclass
class _Attempt:
    tenant: str
    snapshot: bytes | None
    checker: ProcessingChecker | None
    is_active: Callable[[], bool] | None = None
    deadline: float | None = None
    active: bool = True

    def ensure_active(self):
        try:
            if not self.active or (self.is_active is not None and self.is_active() is not True) or (self.deadline is not None and time.monotonic() >= self.deadline):
                raise ProcessingDenied()
        except Exception:
            raise ProcessingDenied() from None


_current: ContextVar[_Attempt | None] = ContextVar("memory_processing_attempt", default=None)


@contextmanager
def processing_scope(tenant: str, snapshot: processing_pb2.Snapshot | None, checker: ProcessingChecker | None, *, is_active=None, deadline=None) -> Iterator[None]:
    if _current.get() is not None or not _valid_tenant(tenant) or snapshot is not None and snapshot.requester_ref != tenant:
        raise ProcessingDenied()
    attempt=_Attempt(tenant, snapshot.SerializeToString() if snapshot is not None else None, checker, is_active, deadline)
    token=_current.set(attempt)
    try: yield
    finally:
        # A child task may inherit ContextVar state but may not outlive the RPC.
        attempt.active=False
        _current.reset(token)


async def check_current_attempt(origin: str | None = None) -> None:
    attempt=_current.get()
    if attempt is None: raise ProcessingDenied()
    attempt.ensure_active()
    if attempt.checker is None: raise ProcessingUnavailable()
    task=asyncio.current_task()
    if task is not None and task.cancelling(): raise asyncio.CancelledError()
    snapshot=None if attempt.snapshot is None else processing_pb2.Snapshot.FromString(attempt.snapshot)
    try:
        if origin is None:
            result=await attempt.checker.check(attempt.tenant,snapshot)
        else:
            check=getattr(attempt.checker,"check_attempt",None)
            if not callable(check): raise ProcessingUnavailable()
            result=await check(attempt.tenant,snapshot,origin)
        if result is not None: raise ProcessingUnavailable()
    except (ProcessingDenied, ProcessingUnavailable): raise
    except Exception: raise ProcessingUnavailable() from None
    if task is not None and task.cancelling(): raise asyncio.CancelledError()
    attempt.ensure_active()
    if _current.get() is not attempt: raise ProcessingDenied()


def request_origin(url) -> str:
    """Derive metadata from the final HTTP URL without retaining its path/query."""
    try:
        parsed=urlsplit(str(url));host=parsed.hostname;port=parsed.port
        if parsed.scheme not in {"http","https"} or not host or parsed.username is not None or parsed.password is not None or parsed.fragment or "%" in host or not host.isascii():
            raise ValueError()
        if port is not None and not 1 <= port <= 65535: raise ValueError()
        if (parsed.scheme,port) in {("http",80),("https",443)}: port=None
        if ":" in host: host="["+host+"]"
        return parsed.scheme+"://"+host+(":"+str(port) if port is not None else "")
    except Exception:
        raise ProcessingDenied() from None


async def check_model_request(request) -> None:
    await check_current_attempt(request_origin(request.url))


def raise_processing_error(error) -> None:
    # Official SDKs wrap request-hook failures. Keep their privacy meaning and
    # never turn a refusal into a retryable generic model failure.
    seen=set()
    while error is not None and id(error) not in seen:
        seen.add(id(error))
        if isinstance(error,(ProcessingDenied,ProcessingUnavailable)): raise error from None
        error=error.__cause__ or error.__context__


class _NoRedirect(HTTPRedirectHandler):
    def redirect_request(self,*args,**kwargs):return None


class HTTPProcessingChecker:
    """Use separate source and actual-attempt RPCs; no fallback or success cache."""
    def __init__(self, base_url: str, token: str, *, timeout: float=5):
        try:
            parsed=urlsplit(base_url); _ = parsed.port
            valid=parsed.scheme in ("http","https") and bool(parsed.hostname) and not parsed.username and not parsed.password and not parsed.query and not parsed.fragment
        except ValueError: valid=False
        if not valid: raise ValueError("MEMORY_WORKER_CORE_URL must be a fixed HTTP(S) base URL")
        if len(token.encode())<32 or any(c.isspace() or unicodedata.category(c)=="Cc" for c in token):
            raise ValueError("MEMORY_WORKER_PROCESSING_CHECKER_TOKEN must be at least 32 bytes without whitespace")
        if not math.isfinite(timeout) or timeout<=0:raise ValueError("MEMORY_WORKER_PROCESSING_CHECK_TIMEOUT must be positive and finite")
        self._url=base_url.rstrip('/')+'/memory.v1.MemoryCore/'
        self._token=token
        self._timeout=timeout

    async def check(self, tenant_ref, snapshot):
        await self._check(tenant_ref,snapshot,None)

    async def check_attempt(self, tenant_ref, snapshot, origin):
        if not isinstance(origin,str) or origin != request_origin(origin): raise ProcessingDenied()
        await self._check(tenant_ref,snapshot,origin)

    async def _check(self, tenant_ref, snapshot, origin):
        body={"tenantRef":tenant_ref,"purpose":"memory.consolidation"}
        if not _valid_tenant(tenant_ref) or snapshot is not None and snapshot.requester_ref != tenant_ref: raise ProcessingDenied()
        if snapshot is not None:body['processing']=MessageToDict(snapshot)
        if origin is not None:body['origin']=origin
        payload=json.dumps(body,separators=(',',':')).encode()
        # Copy before yielding; the background thread receives only immutable bytes.
        await asyncio.to_thread(self._post,payload,"CheckProcessing" if origin is None else "CheckProcessingAttempt")

    def _post(self, payload, method):
        request=Request(self._url+method,data=payload,method='POST',headers={"Content-Type":"application/json","Connect-Protocol-Version":"1","Authorization":"Bearer "+self._token})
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
