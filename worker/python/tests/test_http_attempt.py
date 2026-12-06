from __future__ import annotations

import asyncio
from contextvars import Context
import json

import httpx
import pytest

from memory_core_worker.model import OpenAIResponsesTextModel
from memory_core_worker.processing import ProcessingDenied, ProcessingUnavailable, processing_scope
from test_processing import snapshot


class Checker:
    def __init__(self):
        self.calls = []
        self.allowed = True
    async def check(self, *args): pass
    async def check_attempt(self, tenant, value, origin):
        self.calls.append((tenant, value.SerializeToString() if value else None, origin))
        if not self.allowed: raise ProcessingDenied()


@pytest.fixture
def sdk(monkeypatch):
    monkeypatch.setenv('OPENAI_API_KEY', 'local-test-key')
    monkeypatch.setenv('OPENAI_BASE_URL', 'https://receiver.invalid:8443/v1')
    sent = []
    response = {'status': 200}
    async def send(request):
        sent.append(request)
        if response['status'] == 307:
            return httpx.Response(307, headers={'Location': 'https://other.invalid/responses'})
        if response['status'] == 500:
            return httpx.Response(500, json={'error': {'message': 'unavailable'}})
        return httpx.Response(200, json={'id':'local-response','object':'response','status':'completed',
            'output':[{'type':'message','role':'assistant','content':[{'type':'output_text','text':'NO_CHANGE'}]}]})
    original = httpx.AsyncClient.__init__
    def init(self, *args, **kwargs):
        kwargs['transport'] = httpx.MockTransport(send)
        return original(self, *args, **kwargs)
    monkeypatch.setattr(httpx.AsyncClient, '__init__', init)
    return OpenAIResponsesTextModel('local-test-model'), sent, response


@pytest.mark.asyncio
@pytest.mark.parametrize('allowed', [True, False])
async def test_default_sdk_checks_actual_receiver(sdk, allowed):
    model, sent, _ = sdk
    checker = Checker(); checker.allowed = allowed
    try:
        with processing_scope('owner', snapshot(), checker):
            if allowed:
                assert await model.complete('private input') == 'NO_CHANGE'
            else:
                with pytest.raises(ProcessingDenied): await model.complete('private input')
        assert checker.calls == [('owner', snapshot().SerializeToString(), 'https://receiver.invalid:8443')]
        assert len(sent) == int(allowed)
    finally:
        if model._client is not None: await model._client.close()


@pytest.mark.asyncio
async def test_source_only_checker_cannot_authorize_actual_sdk(sdk):
    model, sent, _ = sdk
    class Old:
        async def check(self, *args): pass
    try:
        with processing_scope('owner', snapshot(), Old()):
            with pytest.raises(ProcessingUnavailable): await model.complete('private input')
        assert sent == []
    finally:
        if model._client is not None: await model._client.close()


@pytest.mark.asyncio
@pytest.mark.parametrize('lost', [True, False])
async def test_actual_http_requires_original_still_active_scope(sdk, lost):
    from memory_core_worker.model import _new_openai_client
    model, sent, _ = sdk
    model._client = _new_openai_client()
    create = model._client.responses.create
    entered, resume = asyncio.Event(), asyncio.Event()
    async def delayed(**kwargs):
        entered.set(); await resume.wait()
        if lost:
            return await asyncio.create_task(create(**kwargs), context=Context())
        return await create(**kwargs)
    model._client.responses.create = delayed
    # SDK with_options returns a copy. Preserve that copy's actual HTTP client
    # while placing the gate immediately after the model-level source check.
    model._client.with_options = lambda **kwargs: model._client
    try:
        with processing_scope('owner', snapshot(), Checker()):
            task = asyncio.create_task(model.complete('private input'))
            await entered.wait()
            if lost:
                resume.set()
                with pytest.raises(ProcessingDenied): await task
        if not lost:
            resume.set()
            with pytest.raises(ProcessingDenied): await task
        assert sent == []
    finally:
        resume.set()
        await model._client.close()


@pytest.mark.asyncio
async def test_nested_scope_cannot_replace_original_admission():
    with processing_scope('owner', snapshot(), Checker()):
        with pytest.raises(ProcessingDenied):
            with processing_scope('other', snapshot('other'), Checker()): pass


@pytest.mark.asyncio
@pytest.mark.parametrize('status', [307, 500])
async def test_default_sdk_does_not_redirect_or_retry(sdk, status):
    from openai import APIStatusError
    model, sent, response = sdk
    response['status'] = status
    checker = Checker()
    try:
        with processing_scope('owner', snapshot(), checker):
            with pytest.raises(APIStatusError): await model.complete('private input')
        assert len(sent) == 1 and len(checker.calls) == 1
    finally:
        if model._client is not None: await model._client.close()


@pytest.mark.asyncio
@pytest.mark.parametrize('condition', ['expired', 'cancelled', 'cancel_during_check'])
async def test_rpc_lifetime_blocks_actual_send(sdk, condition):
    import time
    model, sent, _ = sdk
    active = condition != 'cancelled'
    class LifetimeChecker(Checker):
        async def check_attempt(self, *args):
            nonlocal active
            await super().check_attempt(*args)
            if condition == 'cancel_during_check': active = False
    checker = LifetimeChecker()
    try:
        with processing_scope('owner', snapshot(), checker, is_active=lambda: active,
                              deadline=time.monotonic()-1 if condition == 'expired' else None):
            with pytest.raises(ProcessingDenied): await model.complete('private input')
        assert sent == []
        assert len(checker.calls) == int(condition == 'cancel_during_check')
    finally:
        if model._client is not None: await model._client.close()


@pytest.mark.asyncio
async def test_parent_closes_while_actual_receiver_check_waits(sdk):
    model, sent, _ = sdk
    entered, release = asyncio.Event(), asyncio.Event()
    class Slow(Checker):
        async def check_attempt(self, *args):
            await super().check_attempt(*args)
            entered.set(); await release.wait()
    checker = Slow()
    try:
        with processing_scope('owner', snapshot(), checker):
            task = asyncio.create_task(model.complete('private input'))
            await entered.wait()
        release.set()
        with pytest.raises(ProcessingDenied): await task
        assert len(checker.calls) == 1 and sent == []
    finally:
        release.set()
        if model._client is not None: await model._client.close()
