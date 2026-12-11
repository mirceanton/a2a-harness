"""In a Kagent BYO harness the user's Authorization header arrives as gRPC metadata (S5, item 3).

Kagent's insecure authenticator captures the caller's bearer token and its gateway forwards it to the runtime as
`authorization` metadata; kagent-adk exposes the metadata as `state["headers"]`, which is where the executor reads it.
"""

from __future__ import annotations

from unittest.mock import MagicMock

from kagent.adk._bearer_token import extract_bearer_token
from kagent.core.a2a import KAgentGrpcServerCallContextBuilder


def test_bearer_token_in_grpc_metadata_reaches_the_executor_headers() -> None:
    grpc_context = MagicMock()
    grpc_context.invocation_metadata.return_value = [
        ("x-user-id", "admin@kagent.dev"),
        ("authorization", "Bearer user.jwt.token"),
        ("a2a-version", "1.0"),
    ]

    call_context = KAgentGrpcServerCallContextBuilder().build(grpc_context)

    assert extract_bearer_token(call_context.state["headers"]) == "user.jwt.token"
