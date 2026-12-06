"""Explicit admission for isolated semantic fixtures, not a runtime bypass."""
from memory_core_worker.service import InferenceService as RuntimeService
from memory_core_worker.processing import ProcessingDenied
from memory_core_worker.v1 import inference_pb2 as pb


class FixtureChecker:
    async def check(self, tenant, snapshot):
        if tenant != "semantic-fixture" or snapshot is not None:
            raise ProcessingDenied()


class InferenceService(RuntimeService):
    def __init__(self, model, **options):
        super().__init__(model, checker=FixtureChecker(), **options)


def qualified_request(request):
    return pb.ProcessConsolidationWindowQualifiedRequest(tenant_ref="semantic-fixture", request=request)
