from __future__ import annotations

import pytest

from memory_core_worker.server import Settings, parse_settings


def test_settings_read_explicit_worker_environment() -> None:
    settings = Settings.from_environment(
        {
            "MEMORY_WORKER_GRPC_ADDR": "0.0.0.0:19091",
            "MEMORY_WORKER_OPENAI_MODEL": "test-model",
        }
    )

    assert settings.grpc_address == "0.0.0.0:19091"
    assert settings.openai_model == "test-model"
    assert settings.max_model_input_bytes == 256 * 1024
    assert settings.reasoning_effort is None


def test_settings_read_optional_reasoning_effort() -> None:
    settings = Settings.from_environment(
        {
            "MEMORY_WORKER_OPENAI_MODEL": "test-model",
            "MEMORY_WORKER_REASONING_EFFORT": "none",
        }
    )

    assert settings.reasoning_effort == "none"


def test_settings_require_an_explicit_model() -> None:
    with pytest.raises(ValueError, match="MEMORY_WORKER_OPENAI_MODEL"):
        Settings.from_environment({})


def test_cli_model_can_be_used_without_model_environment() -> None:
    settings = parse_settings(
        ["--listen", "127.0.0.1:29091", "--model", "cli-model"],
        environment={},
    )

    assert settings == Settings(
        grpc_address="127.0.0.1:29091",
        openai_model="cli-model",
        max_model_input_bytes=256 * 1024,
        reasoning_effort=None,
    )


def test_settings_reject_non_positive_input_budget() -> None:
    with pytest.raises(ValueError, match="MEMORY_WORKER_MAX_INPUT_BYTES"):
        Settings.from_environment(
            {
                "MEMORY_WORKER_OPENAI_MODEL": "test-model",
                "MEMORY_WORKER_MAX_INPUT_BYTES": "0",
            }
        )


def test_processing_check_configuration_is_validated_and_secret_is_not_repr():
    environment={"MEMORY_WORKER_OPENAI_MODEL":"test-model", "MEMORY_WORKER_CORE_URL":"http://memoryd:8080", "MEMORY_WORKER_PROCESSING_CHECKER_TOKEN":"private-checker-token-at-least-32-bytes", "MEMORY_WORKER_PROCESSING_CHECK_TIMEOUT_SECONDS":"0.5"}
    settings=Settings.from_environment(environment)
    assert settings.core_url=="http://memoryd:8080" and settings.processing_check_timeout==.5
    assert settings.processing_checker() is not None
    assert environment['MEMORY_WORKER_PROCESSING_CHECKER_TOKEN'] not in repr(settings)
    for invalid in [{"MEMORY_WORKER_CORE_URL":""},{"MEMORY_WORKER_PROCESSING_CHECKER_TOKEN":""},{"MEMORY_WORKER_PROCESSING_CHECK_TIMEOUT_SECONDS":"nan"},{"MEMORY_WORKER_CORE_URL":"https://user:password@host"}]:
        with pytest.raises(ValueError):Settings.from_environment(environment|invalid)
