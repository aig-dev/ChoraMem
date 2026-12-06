from __future__ import annotations

import asyncio
import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import grpc
import pytest

from memory_core_worker.service import InferenceService
from memory_core_worker.v1 import inference_pb2 as pb
from memory_core_worker.v1 import inference_pb2_grpc as rpc
from memory_core_worker.processing import (
    HTTPProcessingChecker, ProcessingDenied, ProcessingUnavailable,
    check_current_attempt, processing_scope,
)
from processing.v1 import processing_pb2 as meta
from test_service import _typed_recollection_request, _paired_formation_request


def snapshot(tenant="owner"):
    return meta.Snapshot(requester_ref=tenant,
        grants=[meta.Grant(controller_ref=tenant, generation=1)],
        sources=[meta.Source(controller_ref=tenant, source_ref="private-source")])


def request(*, tenant="owner", processing=True, window=None):
    args = dict(tenant_ref=tenant, request=window or _typed_recollection_request())
    if processing: args["processing"] = snapshot(tenant)
    return pb.ProcessConsolidationWindowQualifiedRequest(**args)


class Checker:
    def __init__(self): self.calls=[]; self.allowed=True
    async def check(self, tenant, processing):
        self.calls.append((tenant, processing.SerializeToString() if processing else None))
        if not self.allowed: raise ProcessingDenied()


class Model:
    def __init__(self, after=None): self.calls=[]; self.after=after
    async def complete(self, text):
        self.calls.append(text)
        if self.after: self.after()
        return "NO_CHANGE" if len(self.calls)==1 else "NO_MEMORY"


@pytest.mark.asyncio
async def test_each_lane_is_freshly_qualified_without_prompt_metadata():
    checker=Checker(); model=Model()
    result=await InferenceService(model, checker=checker).ProcessConsolidationWindowQualified(request(), None)
    assert result.tagged_text==""
    assert len(model.calls)==2 and len(checker.calls)==2
    assert checker.calls==[("owner",snapshot().SerializeToString())]*2
    assert all("private-source" not in text and "requester_ref" not in text for text in model.calls)


@pytest.mark.asyncio
@pytest.mark.parametrize("controlled", [True,False])
@pytest.mark.parametrize("window", [_typed_recollection_request, _paired_formation_request])
async def test_revoke_or_first_enrollment_stops_the_next_lane_and_retry(controlled,window):
    checker=Checker(); model=Model(lambda:setattr(checker,"allowed",False))
    service=InferenceService(model,checker=checker); value=request(processing=controlled,window=window())
    for _ in range(2):
        with pytest.raises(ProcessingDenied): await service.ProcessConsolidationWindowQualified(value,None)
    assert len(model.calls)==1
    assert len(checker.calls)==3
    assert (checker.calls[0][1] is not None)==controlled


@pytest.mark.asyncio
async def test_no_checker_is_closed_even_for_unregistered_request():
    model=Model()
    for controlled in [True,False]:
        with pytest.raises(ProcessingUnavailable): await InferenceService(model).ProcessConsolidationWindowQualified(request(processing=controlled),None)
    assert model.calls==[]


@pytest.mark.asyncio
async def test_checker_exception_or_ambiguous_return_never_becomes_provider_fallback():
    class Broken:
        async def check(self,*args):raise RuntimeError("private credential")
    class Ambiguous:
        async def check(self,*args):return False
    for checker in [Broken(),Ambiguous()]:
        model=Model()
        with pytest.raises(ProcessingUnavailable) as error:
            await InferenceService(model,checker=checker).ProcessConsolidationWindowQualified(request(),None)
        assert "private credential" not in str(error.value) and model.calls==[]


@pytest.mark.asyncio
async def test_cancellation_during_check_never_calls_model():
    entered=asyncio.Event()
    class Slow:
        async def check(self,*args):entered.set();await asyncio.Event().wait()
    model=Model();task=asyncio.create_task(InferenceService(model,checker=Slow()).ProcessConsolidationWindowQualified(request(),None))
    await entered.wait();task.cancel()
    with pytest.raises(asyncio.CancelledError):await task
    assert model.calls==[]


@pytest.mark.asyncio
async def test_concurrent_scopes_are_isolated_and_child_cannot_outlive_scope():
    checker=Checker(); ready=asyncio.Event(); count=0
    class Concurrent:
        async def complete(self,text):
            nonlocal count
            count+=1
            if count==2:ready.set()
            await ready.wait()
            await check_current_attempt()
            return "NO_CHANGE"
    service=InferenceService(Concurrent(),checker=checker)
    await asyncio.gather(*[service.ProcessConsolidationWindowQualified(request(tenant=tenant,window=pb.ProcessConsolidationWindowRequest(window_text="private")),None) for tenant in ["a","b"]])
    for tenant in ["a","b"]:assert checker.calls.count((tenant,snapshot(tenant).SerializeToString()))==2
    resume=asyncio.Event()
    async def escaped():await resume.wait();await check_current_attempt()
    with processing_scope("owner",snapshot(),checker):task=asyncio.create_task(escaped())
    resume.set()
    with pytest.raises(ProcessingDenied):await task
    with pytest.raises(ProcessingDenied):await check_current_attempt()


@pytest.mark.asyncio
async def test_wire_legacy_denied_qualified_errors_are_typed():
    checker=Checker();checker.allowed=False;model=Model();server=grpc.aio.server()
    rpc.add_InferenceWorkerServicer_to_server(InferenceService(model,checker=checker),server)
    port=server.add_insecure_port("127.0.0.1:0");await server.start()
    try:
        async with grpc.aio.insecure_channel(f"127.0.0.1:{port}") as channel:
            stub=rpc.InferenceWorkerStub(channel)
            for call,value,code in [(stub.ProcessConsolidationWindow,pb.ProcessConsolidationWindowRequest(),grpc.StatusCode.UNIMPLEMENTED),(stub.ProcessConsolidationWindowQualified,request(),grpc.StatusCode.FAILED_PRECONDITION)]:
                with pytest.raises(grpc.aio.AioRpcError) as error:await call(value)
                assert error.value.code()==code
        assert model.calls==[]
    finally:await server.stop(None)


@pytest.mark.asyncio
async def test_http_checker_is_strict_read_only_uncached_and_does_not_redirect():
    calls=[]; response={"status":200,"body":b"{}"}; token="local-check-token-32-characters-minimum"
    class Handler(BaseHTTPRequestHandler):
        def log_message(self,*args):pass
        def do_POST(self):
            calls.append((self.path,self.headers.get("Authorization"),json.loads(self.rfile.read(int(self.headers['Content-Length'])))))
            self.send_response(response['status']);self.send_header("Location","/should-not-follow");self.end_headers();self.wfile.write(response['body'])
    server=ThreadingHTTPServer(('127.0.0.1',0),Handler);threading.Thread(target=server.serve_forever,daemon=True).start()
    try:
        checker=HTTPProcessingChecker(f'http://127.0.0.1:{server.server_port}',token,timeout=.5)
        await checker.check("owner",snapshot());await checker.check("owner",None)
        assert len(calls)==2 and all(c[0]=='/memory.v1.MemoryCore/CheckProcessing' and c[1]=='Bearer '+token for c in calls)
        assert calls[0][2]=={"tenantRef":"owner","purpose":"memory.consolidation","processing":{"requesterRef":"owner","grants":[{"controllerRef":"owner","generation":"1"}],"sources":[{"controllerRef":"owner","sourceRef":"private-source"}]}}
        assert 'processing' not in calls[1][2]
        await checker.check_attempt("owner",snapshot(),"https://model.example")
        assert calls[-1][0]=='/memory.v1.MemoryCore/CheckProcessingAttempt'
        assert calls[-1][2]=={**calls[0][2],'origin':'https://model.example'}
        response.update(status=404,body=b'{"code":"unimplemented"}')
        before=len(calls)
        with pytest.raises(ProcessingUnavailable):await checker.check_attempt('owner',snapshot(),'https://model.example')
        assert len(calls)==before+1 and calls[-1][0].endswith('/CheckProcessingAttempt')

        for status,body in [(302,b'{}'),(200,b''),(200,b'{"allowed":true}'),(200,b'{} {}'),(200,b' '*4097),(503,b'private error')]:
            response.update(status=status,body=body);before=len(calls)
            with pytest.raises(ProcessingUnavailable):await checker.check('owner',snapshot())
            assert len(calls)==before+1
        response.update(status=400,body=b'{"code":"failed_precondition","message":"private error"}')
        with pytest.raises(ProcessingDenied):await checker.check('owner',snapshot())
    finally:server.shutdown();server.server_close()


@pytest.mark.asyncio
async def test_provider_rechecks_after_lane_admission_before_actual_http():
    from memory_core_worker.model import OpenAIResponsesTextModel
    checker=Checker(); external=[]
    class Client:
        def __init__(self):self.responses=self
        def with_options(self,**options):
            assert options=={"max_retries":0}
            checker.allowed=False
            return self
        async def create(self,**request):external.append(request);raise AssertionError("must not reach HTTP")
    model=OpenAIResponsesTextModel("local-test",client=Client())
    with pytest.raises(ProcessingDenied):
        await InferenceService(model,checker=checker).ProcessConsolidationWindowQualified(request(),None)
    assert external==[] and len(checker.calls)==2


@pytest.mark.asyncio
async def test_callback_cannot_mutate_the_frozen_snapshot_for_later_attempts():
    seen=[]
    class Mutating:
        async def check(self,tenant,value):
            seen.append(value.grants[0].generation)
            value.grants[0].generation=99
    model=Model()
    await InferenceService(model,checker=Mutating()).ProcessConsolidationWindowQualified(request(),None)
    assert seen==[1,1] and len(model.calls)==2
