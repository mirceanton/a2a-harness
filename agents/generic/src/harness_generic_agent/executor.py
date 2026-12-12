"""A2A executor: turns a message into a configured, user-authenticated ADK run, or into a structured error."""

from __future__ import annotations

import logging
import uuid
from typing import Any

from a2a.server.agent_execution.context import RequestContext
from a2a.server.events import Event as A2AEvent
from a2a.server.events.event_queue_v2 import EventQueue
from a2a.types import Message, Part, Role, Task, TaskState, TaskStatus, TaskStatusUpdateEvent
from google.protobuf.json_format import MessageToDict, ParseDict
from google.protobuf.struct_pb2 import Value
from kagent.adk._agent_executor import A2aAgentExecutor, A2aAgentExecutorConfig
from kagent.adk._bearer_token import extract_bearer_token
from kagent.core.a2a import now_timestamp
from opentelemetry import context as otel_context

from .agent import Turn, build_toolset, current_turn, trace_from_headers
from .attachments import normalize_message
from .errors import MCP_UNAVAILABLE, UNAUTHENTICATED, HarnessError
from .exchange import TokenExchanger
from .request import TurnConfig
from .settings import Settings
from .upstream import ErrorSink

logger = logging.getLogger(__name__)

# Metadata key on the final status update listing every structured error seen during the turn.
ERRORS_METADATA_KEY = "harness.mirceanton.com/errors"


def error_message(errors: list[HarnessError]) -> Message:
    """An agent message for a failed task: readable text first, then the structured error as a data part."""
    first = errors[0]
    data = ParseDict({"error": first.to_dict()}, Value())
    return Message(
        message_id=str(uuid.uuid4()),
        role=Role.ROLE_AGENT,
        parts=[Part(text=first.message), Part(data=data)],
    )


class _ErrorReportingQueue:
    """Adds the turn's structured errors to the status update that ends it."""

    _TERMINAL = frozenset({TaskState.TASK_STATE_FAILED, TaskState.TASK_STATE_COMPLETED})

    def __init__(self, queue: EventQueue, sink: ErrorSink) -> None:
        self._queue = queue
        self._sink = sink

    async def enqueue_event(self, event: A2AEvent) -> None:
        reported = [*self._sink.errors, *self._sink.warnings]
        if isinstance(event, TaskStatusUpdateEvent) and event.status.state in self._TERMINAL and reported:
            event.metadata.update({ERRORS_METADATA_KEY: [e.to_dict() for e in reported]})
            if event.status.state == TaskState.TASK_STATE_FAILED and self._sink.errors:
                event.status.message.CopyFrom(error_message(self._sink.errors))
        await self._queue.enqueue_event(event)

    def __getattr__(self, name: str) -> Any:
        return getattr(self._queue, name)


class GenericAgentExecutor(A2aAgentExecutor):
    def __init__(
        self,
        *,
        settings: Settings,
        exchanger: TokenExchanger,
        runner: Any,
        config: A2aAgentExecutorConfig | None = None,
    ) -> None:
        super().__init__(runner=runner, config=config)
        self._settings = settings
        self._exchanger = exchanger

    async def execute(self, context: RequestContext, event_queue: EventQueue) -> None:
        sink = ErrorSink()
        try:
            turn = await self._prepare(context, sink)
        except HarnessError as error:
            logger.info("rejected turn: %s", error.code)
            await self._publish_structured_failure(context, event_queue, error)
            return
        logger.info("turn model=%s mcp_servers=%s", turn.config.model, list(turn.config.mcp_servers))
        reset = current_turn.set(turn)
        incoming = trace_from_headers(getattr(context.call_context, "state", {}).get("headers", {}))
        detach = otel_context.attach(incoming) if incoming is not None else None
        try:
            await super().execute(context, _ErrorReportingQueue(event_queue, sink))
        finally:
            if detach is not None:
                otel_context.detach(detach)
            current_turn.reset(reset)

    async def _prepare(self, context: RequestContext, sink: ErrorSink) -> Turn:
        message = context.message
        metadata = MessageToDict(message.metadata) if message is not None and message.metadata else {}
        config = TurnConfig.parse(metadata, self._settings)
        headers = getattr(context.call_context, "state", {}).get("headers", {})
        user_token = extract_bearer_token(headers if isinstance(headers, dict) else {})
        if user_token is None:
            raise HarnessError(UNAUTHENTICATED, "the request carries no user token")
        gateway_token = await self._exchanger.exchange(user_token)
        if message is not None:
            sink.warnings.extend(await normalize_message(message, self._settings))
        toolsets = [build_toolset(self._settings, gateway_token, sink, server) for server in config.mcp_servers]
        turn = Turn(config=config, gateway_token=gateway_token, sink=sink, toolsets=toolsets)
        await self._connect_toolsets(turn)
        return turn

    async def _connect_toolsets(self, turn: Turn) -> None:
        """Open every MCP session before the model runs. ADK would otherwise drop a toolset that fails to load and
        answer without it, hiding "not connected" from the user. The sessions are reused by the run."""
        try:
            for server, toolset in zip(turn.config.mcp_servers, turn.toolsets, strict=True):
                try:
                    await toolset.get_tools()
                except Exception as error:
                    if turn.sink.errors:
                        raise turn.sink.errors[0] from None
                    logger.warning("MCP server %s failed to initialise: %s", server, type(error).__name__)
                    raise HarnessError(
                        MCP_UNAVAILABLE, f"MCP server {server} could not be reached", server=server
                    ) from None
        except BaseException:
            for toolset in turn.toolsets:
                await toolset.close()
            raise

    async def _publish_structured_failure(
        self, context: RequestContext, event_queue: EventQueue, error: HarnessError
    ) -> None:
        if context.current_task is None:  # the first event of a new task must be the task itself
            submitted = TaskStatus(state=TaskState.TASK_STATE_SUBMITTED, timestamp=now_timestamp())
            await event_queue.enqueue_event(
                Task(id=context.task_id, context_id=context.context_id, status=submitted, history=[context.message])
            )
        event = TaskStatusUpdateEvent(
            task_id=context.task_id,
            context_id=context.context_id,
            status=TaskStatus(
                state=TaskState.TASK_STATE_FAILED, timestamp=now_timestamp(), message=error_message([error])
            ),
        )
        event.metadata.update({ERRORS_METADATA_KEY: [error.to_dict()]})
        await event_queue.enqueue_event(event)
