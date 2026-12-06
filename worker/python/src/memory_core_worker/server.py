from __future__ import annotations

import argparse
import asyncio
from collections.abc import Mapping, Sequence
from dataclasses import dataclass, field
import math
import os
import logging

import grpc
from grpc_health.v1 import health, health_pb2, health_pb2_grpc

from .model import OpenAIResponsesTextModel, TextModel
from .processing import HTTPProcessingChecker, ProcessingChecker
from .service import DEFAULT_MAX_MODEL_INPUT_BYTES, InferenceService
from .telemetry import LangfuseTelemetry
from .v1 import inference_pb2_grpc


@dataclass(frozen=True, slots=True)
class Settings:
    grpc_address: str
    openai_model: str
    max_model_input_bytes: int
    reasoning_effort: str | None
    core_url: str = ""
    processing_checker_token: str = field(default="", repr=False)
    processing_check_timeout: float = 5

    def processing_checker(self):
        if not self.core_url: return None
        return HTTPProcessingChecker(self.core_url, self.processing_checker_token, timeout=self.processing_check_timeout)

    @classmethod
    def from_environment(cls, environment: Mapping[str, str] = os.environ) -> Settings:
        return _validated_settings(
            grpc_address=environment.get(
                "MEMORY_WORKER_GRPC_ADDR", "127.0.0.1:8082"
            ),
            openai_model=environment.get("MEMORY_WORKER_OPENAI_MODEL", ""),
            max_model_input_bytes=environment.get(
                "MEMORY_WORKER_MAX_INPUT_BYTES", str(DEFAULT_MAX_MODEL_INPUT_BYTES)
            ),
            reasoning_effort=environment.get("MEMORY_WORKER_REASONING_EFFORT", ""),
            core_url=environment.get("MEMORY_WORKER_CORE_URL", ""),
            processing_checker_token=environment.get("MEMORY_WORKER_PROCESSING_CHECKER_TOKEN", ""),
            processing_check_timeout=environment.get("MEMORY_WORKER_PROCESSING_CHECK_TIMEOUT_SECONDS", "5"),

        )


async def serve(
    model: TextModel, grpc_address: str, max_model_input_bytes: int,
    *, telemetry: LangfuseTelemetry | None = None,
    checker: ProcessingChecker | None = None,
) -> None:
    server = grpc.aio.server()
    health_service = health.aio.HealthServicer()
    await health_service.set("memory.inference.v1.InferenceWorker", health_pb2.HealthCheckResponse.SERVING)
    health_pb2_grpc.add_HealthServicer_to_server(health_service, server)
    inference_pb2_grpc.add_InferenceWorkerServicer_to_server(
        InferenceService(model, max_model_input_bytes=max_model_input_bytes, telemetry=telemetry, checker=checker), server
    )
    if server.add_insecure_port(grpc_address) == 0:
        raise RuntimeError(f"could not bind gRPC server to {grpc_address}")
    await server.start()
    try:
        await server.wait_for_termination()
    finally:
        await server.stop(grace=5)
        if telemetry is not None:
            telemetry.close(timeout=1)


def parse_settings(
    argv: Sequence[str] | None = None,
    *,
    environment: Mapping[str, str] = os.environ,
) -> Settings:
    parser = argparse.ArgumentParser(
        description="Memory Core stateless reference inference Worker"
    )
    parser.add_argument(
        "--listen",
        default=environment.get("MEMORY_WORKER_GRPC_ADDR", "127.0.0.1:8082"),
    )
    parser.add_argument(
        "--model", default=environment.get("MEMORY_WORKER_OPENAI_MODEL", "")
    )
    parser.add_argument(
        "--max-input-bytes",
        default=environment.get(
            "MEMORY_WORKER_MAX_INPUT_BYTES", str(DEFAULT_MAX_MODEL_INPUT_BYTES)
        ),
    )
    parser.add_argument(
        "--reasoning-effort",
        default=environment.get("MEMORY_WORKER_REASONING_EFFORT", ""),
    )
    args = parser.parse_args(argv)
    return _validated_settings(
        grpc_address=args.listen,
        openai_model=args.model,
        max_model_input_bytes=args.max_input_bytes,
        reasoning_effort=args.reasoning_effort,
            core_url=environment.get("MEMORY_WORKER_CORE_URL", ""),
            processing_checker_token=environment.get("MEMORY_WORKER_PROCESSING_CHECKER_TOKEN", ""),
            processing_check_timeout=environment.get("MEMORY_WORKER_PROCESSING_CHECK_TIMEOUT_SECONDS", "5"),

    )


def main(argv: Sequence[str] | None = None) -> None:
    logging.basicConfig(level=logging.INFO, format="%(levelname)s %(name)s %(message)s")
    settings = parse_settings(argv)
    model = OpenAIResponsesTextModel(
        settings.openai_model,
        reasoning_effort=settings.reasoning_effort,
    )
    try:
        asyncio.run(
            serve(model, settings.grpc_address, settings.max_model_input_bytes,
                  telemetry=LangfuseTelemetry.from_environment(model=settings.openai_model),
                  checker=settings.processing_checker())
        )
    except KeyboardInterrupt:
        pass


def _validated_settings(
    *,
    grpc_address: str,
    openai_model: str,
    max_model_input_bytes: str,
    reasoning_effort: str,
    core_url: str = "",
    processing_checker_token: str = "",
    processing_check_timeout: str = "5",
) -> Settings:
    grpc_address = grpc_address.strip()
    openai_model = openai_model.strip()
    if not grpc_address:
        raise ValueError("MEMORY_WORKER_GRPC_ADDR must not be empty")
    if not openai_model:
        raise ValueError("MEMORY_WORKER_OPENAI_MODEL is required")
    try:
        parsed_max_input_bytes = int(max_model_input_bytes)
    except ValueError as error:
        raise ValueError("MEMORY_WORKER_MAX_INPUT_BYTES must be a positive integer") from error
    if parsed_max_input_bytes <= 0:
        raise ValueError("MEMORY_WORKER_MAX_INPUT_BYTES must be a positive integer")
    if bool(core_url) != bool(processing_checker_token):
        raise ValueError("MEMORY_WORKER_CORE_URL and MEMORY_WORKER_PROCESSING_CHECKER_TOKEN must be configured together")
    try: timeout=float(processing_check_timeout)
    except ValueError: raise ValueError("MEMORY_WORKER_PROCESSING_CHECK_TIMEOUT_SECONDS must be positive and finite") from None
    if not math.isfinite(timeout) or timeout<=0:
        raise ValueError("MEMORY_WORKER_PROCESSING_CHECK_TIMEOUT_SECONDS must be positive and finite")
    if core_url: HTTPProcessingChecker(core_url,processing_checker_token,timeout=timeout)
    return Settings(
        grpc_address=grpc_address,
        openai_model=openai_model,
        max_model_input_bytes=parsed_max_input_bytes,
        reasoning_effort=reasoning_effort.strip() or None,
        core_url=core_url,processing_checker_token=processing_checker_token,processing_check_timeout=timeout,
    )
