"""File parts of a user message: fetched, decoded or reported, never dropped silently."""

from __future__ import annotations

import base64
import io
import logging
from dataclasses import replace
from typing import Any

import httpx
import pytest
import respx
from a2a.types import Message, Part, Role, TaskState, TaskStatus, TaskStatusUpdateEvent
from conftest import Env, make_settings, send
from pypdf import PdfWriter
from starlette.applications import Starlette
from starlette.responses import Response
from starlette.routing import Route
from test_agent import chat_config, task_text

from harness_generic_agent.attachments import normalize_message
from harness_generic_agent.errors import ATTACHMENT_UNSUPPORTED, UPSTREAM_FORBIDDEN, HarnessError
from harness_generic_agent.executor import ERRORS_METADATA_KEY, _ErrorReportingQueue
from harness_generic_agent.settings import DEFAULT_ATTACHMENT_ORIGINS, Settings, attachment_origin
from harness_generic_agent.upstream import ErrorSink

SIGNED_URL = "https://s3.example.test/bucket/key?X-Amz-Signature=sig-secret&X-Amz-Credential=cred-secret"
PNG = base64.b64decode(
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGNgYGD4DwABBAEAfbLI3wAAAABJRU5ErkJggg=="
)


@pytest.fixture
def settings() -> Settings:
    return make_settings("http://kc.test", "http://gw.test", attachment_max_bytes=1000, attachment_text_chars=50)


def message(*parts: Part) -> Message:
    return Message(message_id="m", role=Role.ROLE_USER, parts=[Part(text="look"), *parts])


def url_part(name: str = "notes.txt", mime: str = "text/plain", url: str = SIGNED_URL) -> Part:
    return Part(url=url, filename=name, media_type=mime)


def pdf_bytes(text: str | None) -> bytes:
    writer = PdfWriter()
    page = writer.add_blank_page(200, 200)
    if text:
        from pypdf.generic import DecodedStreamObject, DictionaryObject, NameObject

        font = DictionaryObject(
            {
                NameObject("/Type"): NameObject("/Font"),
                NameObject("/Subtype"): NameObject("/Type1"),
                NameObject("/BaseFont"): NameObject("/Helvetica"),
            }
        )
        page[NameObject("/Resources")] = DictionaryObject(
            {NameObject("/Font"): DictionaryObject({NameObject("/F1"): writer._add_object(font)})}
        )
        stream = DecodedStreamObject()
        stream.set_data(f"BT /F1 12 Tf 20 100 Td ({text}) Tj ET".encode())
        page[NameObject("/Contents")] = writer._add_object(stream)
    out = io.BytesIO()
    writer.write(out)
    return out.getvalue()


@respx.mock
async def test_url_part_is_fetched_and_text_decoded(settings: Settings) -> None:
    route = respx.get(SIGNED_URL).respond(200, content=b"hello \xff world")
    msg = message(url_part())

    warnings = await normalize_message(msg, settings)

    assert warnings == [] and route.call_count == 1
    assert [p.text for p in msg.parts] == [
        "look",
        "[attachment notes.txt (text/plain) begins]\nhello � world\n[attachment notes.txt ends]",
    ]


@respx.mock
async def test_text_like_files_by_mime_and_extension(settings: Settings) -> None:
    respx.get(SIGNED_URL).respond(200, content=b"a: 1")
    for name, mime in [("c.yaml", "application/yaml"), ("main.go", "")]:
        msg = message(url_part(name, mime))
        assert await normalize_message(msg, settings) == []
        assert "a: 1" in msg.parts[1].text and name in msg.parts[1].text
    msg = message(url_part("data.bin", "application/octet-stream"))
    warnings = await normalize_message(msg, settings)
    assert [w.code for w in warnings] == [ATTACHMENT_UNSUPPORTED]


@respx.mock
async def test_long_text_is_cut_with_a_marker(settings: Settings) -> None:
    respx.get(SIGNED_URL).respond(200, content=b"x" * 200)
    msg = message(url_part())
    assert await normalize_message(msg, settings) == []
    assert "x" * 50 + "\n[... cut after 50 characters]" in msg.parts[1].text
    assert "x" * 51 not in msg.parts[1].text


async def test_images_pass_as_inline_parts(settings: Settings) -> None:
    with respx.mock:
        respx.get(SIGNED_URL).respond(200, content=PNG)
        fetched = message(url_part("p.png", "image/png"))
        assert await normalize_message(fetched, settings) == []
    inline = message(Part(raw=PNG, filename="q.png", media_type="image/png"))
    assert await normalize_message(inline, settings) == []
    for msg in (fetched, inline):
        assert msg.parts[1].raw == PNG and msg.parts[1].media_type == "image/png" and not msg.parts[1].url


@respx.mock
async def test_over_the_cap_is_reported_not_dropped(settings: Settings) -> None:
    respx.get(SIGNED_URL).respond(200, content=b"x" * 1001)  # no usable content-length either way: streamed count
    msg = message(url_part("big.txt"))

    warnings = await normalize_message(msg, settings)

    assert len(warnings) == 1 and warnings[0].code == ATTACHMENT_UNSUPPORTED
    expected = (
        "[attachment big.txt (text/plain, unknown size) could not be passed to the model: "
        "it is larger than the 1000 B limit]"
    )
    assert msg.parts[1].text == expected == warnings[0].message


@respx.mock
async def test_content_length_over_the_cap_is_refused_before_reading(settings: Settings) -> None:
    respx.get(SIGNED_URL).respond(200, headers={"content-length": "5000"}, content=b"x" * 5000)
    msg = message(url_part())
    assert [w.code for w in await normalize_message(msg, settings)] == [ATTACHMENT_UNSUPPORTED]


@respx.mock
@pytest.mark.parametrize("failure", [httpx.ConnectError("boom " + SIGNED_URL), httpx.ReadTimeout("slow"), 403, 404])
async def test_fetch_failures_are_reported_without_the_url(settings: Settings, failure: Any) -> None:
    route = respx.get(SIGNED_URL)
    if isinstance(failure, int):
        route.respond(failure)
    else:
        route.mock(side_effect=failure)
    msg = message(url_part())

    warnings = await normalize_message(msg, settings)

    assert [w.code for w in warnings] == [ATTACHMENT_UNSUPPORTED]
    for text in (msg.parts[1].text, warnings[0].message):
        assert "could not be passed to the model: downloading it" in text
        assert "sig-secret" not in text and "cred-secret" not in text and "s3.example.test" not in text


@respx.mock
async def test_redirects_are_not_followed(settings: Settings) -> None:
    target = respx.get(SIGNED_URL + "-redirected").respond(200, content=b"must not be read")
    respx.get(SIGNED_URL).respond(302, headers={"location": SIGNED_URL + "-redirected"})
    msg = message(url_part())

    warnings = await normalize_message(msg, settings)

    assert [w.code for w in warnings] == [ATTACHMENT_UNSUPPORTED]
    assert "HTTP 302" in warnings[0].message and target.call_count == 0
    assert "sig-secret" not in msg.parts[1].text


@respx.mock
async def test_non_http_addresses_are_refused_without_a_request(settings: Settings) -> None:
    # No route is registered: any attempted fetch would fail the test.
    warnings = await normalize_message(message(url_part(url="file:///etc/passwd")), settings)
    assert [w.code for w in warnings] == [ATTACHMENT_UNSUPPORTED]
    assert "not an http(s) URL" in warnings[0].message


@respx.mock
async def test_unusable_urls_are_reported_not_raised(settings: Settings) -> None:
    # httpx.InvalidURL is not an HTTPError; it must not escape with the URL in its message.
    msg = message(url_part(url="https://host:notaport/key?X-Amz-Signature=sig-secret"))
    warnings = await normalize_message(msg, settings)
    assert [w.code for w in warnings] == [ATTACHMENT_UNSUPPORTED]
    assert "not a usable URL" in warnings[0].message
    assert "sig-secret" not in warnings[0].message and "notaport" not in warnings[0].message


@respx.mock
async def test_unexpected_fetch_errors_are_reported_without_the_url(settings: Settings) -> None:
    respx.get(SIGNED_URL).mock(side_effect=RuntimeError("boom " + SIGNED_URL))
    msg = message(url_part())
    warnings = await normalize_message(msg, settings)
    assert [w.code for w in warnings] == [ATTACHMENT_UNSUPPORTED]
    assert "downloading it failed (RuntimeError)" in warnings[0].message
    assert "sig-secret" not in warnings[0].message and "s3.example.test" not in warnings[0].message


@respx.mock
async def test_fetches_are_limited_to_the_allowed_origins(settings: Settings) -> None:
    allowed = replace(
        settings, attachment_allowed_origins=frozenset({attachment_origin(httpx.URL("https://s3.example.test"))})
    )
    route = respx.get(SIGNED_URL).respond(200, content=b"ok")
    assert await normalize_message(message(url_part()), allowed) == []
    assert route.call_count == 1
    # Host case and an explicit default port normalize to the same origin.
    variant = SIGNED_URL.replace("s3.example.test", "S3.Example.Test:443")
    respx.get(variant).respond(200, content=b"ok")
    assert await normalize_message(message(url_part(url=variant)), allowed) == []


@respx.mock
async def test_other_origins_are_refused_without_a_request(settings: Settings) -> None:
    route = respx.get(SIGNED_URL).respond(200, content=b"ok")
    restricted = replace(settings, attachment_allowed_origins=frozenset({"https://elsewhere.example:443"}))

    warnings = await normalize_message(message(url_part()), restricted)

    assert route.call_count == 0
    assert [w.code for w in warnings] == [ATTACHMENT_UNSUPPORTED]
    assert "not an allowed attachment origin" in warnings[0].message
    assert "sig-secret" not in warnings[0].message and "s3.example.test" not in warnings[0].message


_MINIMAL_ENV = {
    "GENERIC_AGENT_LLM_BASE_URL": "http://gw.test/v1",
    "GENERIC_AGENT_MCP_BASE_URL": "http://gw.test/mcp",
    "GENERIC_AGENT_ALLOWED_MODELS": "model-a",
    "GENERIC_AGENT_TOKEN_URL": "http://kc.test/token",
    "GENERIC_AGENT_CLIENT_ID": "harness-generic-agent",
}


def test_attachment_origins_setting() -> None:
    default = Settings.from_env(_MINIMAL_ENV).attachment_allowed_origins
    assert default == frozenset({attachment_origin(httpx.URL(DEFAULT_ATTACHMENT_ORIGINS))})
    parsed = Settings.from_env(
        {**_MINIMAL_ENV, "GENERIC_AGENT_ATTACHMENT_ORIGINS": "https://A.example, http://b.example:8080"}
    )
    assert parsed.attachment_allowed_origins == frozenset({"https://a.example:443", "http://b.example:8080"})
    assert (
        Settings.from_env({**_MINIMAL_ENV, "GENERIC_AGENT_ATTACHMENT_ORIGINS": ""}).attachment_allowed_origins
        == frozenset()
    )
    for bad in (
        "https://a.example/path",
        "ftp://a.example",
        "https://a.example?q=1",
        "https://a.example#f",
        "https://a.example:bad",
    ):
        with pytest.raises(ValueError, match="ATTACHMENT_ORIGINS"):
            Settings.from_env({**_MINIMAL_ENV, "GENERIC_AGENT_ATTACHMENT_ORIGINS": bad})


async def test_pdf_text_is_extracted(settings: Settings) -> None:
    msg = message(Part(raw=pdf_bytes("Quarterly report"), filename="r.pdf", media_type="application/pdf"))
    assert await normalize_message(msg, settings) == []
    assert msg.parts[1].text.startswith("[attachment r.pdf (application/pdf) begins]\nQuarterly report")


async def test_pdf_without_text_is_unsupported(settings: Settings) -> None:
    msg = message(Part(raw=pdf_bytes(None), filename="scan.pdf", media_type="application/pdf"))
    warnings = await normalize_message(msg, settings)
    assert "no extractable text" in warnings[0].message
    broken = message(Part(raw=b"not a pdf", filename="b.pdf", media_type="application/pdf"))
    assert "could not be read as a PDF" in (await normalize_message(broken, settings))[0].message


async def test_encrypted_pdf_is_reported_as_password_protected(settings: Settings) -> None:
    writer = PdfWriter()
    writer.add_blank_page(200, 200)
    writer.encrypt("secret", algorithm="RC4-128")  # no cryptography extra needed to write it
    out = io.BytesIO()
    writer.write(out)

    msg = message(Part(raw=out.getvalue(), filename="locked.pdf", media_type="application/pdf"))
    warnings = await normalize_message(msg, settings)

    assert [w.code for w in warnings] == [ATTACHMENT_UNSUPPORTED]
    assert "password-protected" in warnings[0].message


async def test_unsupported_types_get_a_note_and_a_warning_each(settings: Settings) -> None:
    msg = message(
        Part(raw=b"PK\x03\x04", filename="a.zip", media_type="application/zip"),
        Part(raw=b"\x00\x01", filename="b.mp3", media_type="audio/mpeg"),
        Part(text="after"),
    )
    warnings = await normalize_message(msg, settings)
    assert [w.code for w in warnings] == [ATTACHMENT_UNSUPPORTED] * 2
    assert [p.text for p in msg.parts] == [
        "look",
        "[attachment a.zip (application/zip, 4 B) could not be passed to the model: "
        "this file type is not supported (images, PDFs and text files are)]",
        "[attachment b.mp3 (audio/mpeg, 2 B) could not be passed to the model: "
        "this file type is not supported (images, PDFs and text files are)]",
        "after",
    ]


async def test_messages_without_files_are_untouched(settings: Settings) -> None:
    msg = message()
    assert await normalize_message(msg, settings) == []
    assert [p.text for p in msg.parts] == ["look"]


@respx.mock
async def test_the_url_is_never_logged(settings: Settings, caplog: pytest.LogCaptureFixture) -> None:
    caplog.set_level(logging.DEBUG)
    respx.get(SIGNED_URL).respond(200, content=b"fine")
    respx.get(SIGNED_URL + "2").respond(500)
    await normalize_message(message(url_part(), url_part("b.txt", url=SIGNED_URL + "2")), settings)
    assert "sig-secret" not in caplog.text and "cred-secret" not in caplog.text and "s3.example.test" not in caplog.text


class _Queue:
    def __init__(self) -> None:
        self.events: list[Any] = []

    async def enqueue_event(self, event: Any) -> None:
        self.events.append(event)


async def test_warnings_ride_the_final_update_without_failing_the_turn() -> None:
    sink = ErrorSink()
    sink.warnings.append(HarnessError(ATTACHMENT_UNSUPPORTED, "note"))
    queue = _Queue()
    wrapped = _ErrorReportingQueue(queue, sink)  # type: ignore[arg-type]

    done = TaskStatusUpdateEvent(task_id="t", context_id="c", status=TaskStatus(state=TaskState.TASK_STATE_COMPLETED))
    await wrapped.enqueue_event(done)
    assert dict(queue.events[0].metadata)[ERRORS_METADATA_KEY] == [{"code": ATTACHMENT_UNSUPPORTED, "message": "note"}]

    # A real error decides a failed turn's message; the warning only appears in the list.
    sink.errors.append(HarnessError(UPSTREAM_FORBIDDEN, "forbidden"))
    failed = TaskStatusUpdateEvent(task_id="t", context_id="c", status=TaskStatus(state=TaskState.TASK_STATE_FAILED))
    await wrapped.enqueue_event(failed)
    assert queue.events[1].status.message.parts[0].text == "forbidden"
    assert [e["code"] for e in dict(queue.events[1].metadata)[ERRORS_METADATA_KEY]] == [
        UPSTREAM_FORBIDDEN,
        ATTACHMENT_UNSUPPORTED,
    ]


# --- the whole agent ---------------------------------------------------------------------------------------------


async def _file_server() -> Starlette:
    async def notes(_: Any) -> Response:
        return Response(b"remember the milk", media_type="text/plain")

    async def photo(_: Any) -> Response:
        return Response(PNG, media_type="image/png")

    return Starlette(routes=[Route("/notes.txt", notes), Route("/photo.png", photo)])


async def test_agent_passes_files_to_the_model_and_reports_unsupported_ones(
    env: Env, caplog: pytest.LogCaptureFixture
) -> None:
    from mocks import serve

    caplog.set_level(logging.DEBUG)
    async with serve(await _file_server()) as base:
        files = [
            {"url": f"{base}/notes.txt?X-Amz-Signature=sig-secret", "filename": "notes.txt", "mediaType": "text/plain"},
            {"url": f"{base}/photo.png?X-Amz-Signature=sig-secret", "filename": "photo.png", "mediaType": "image/png"},
            {"raw": base64.b64encode(b"PK\x03\x04").decode(), "filename": "a.zip", "mediaType": "application/zip"},
        ]
        task = await send(env, "what is attached?", chat_config(), files=files)

    assert task["status"]["state"] == "TASK_STATE_COMPLETED", task
    assert "hello from model-a" in task_text(task)
    content = env.gateway.llm_calls[-1]["body"]["messages"][-1]["content"]
    texts = [c["text"] for c in content if c["type"] == "text"]
    images = [c["image_url"]["url"] for c in content if c["type"] == "image_url"]
    joined = "\n".join(texts)
    assert "what is attached?" in joined
    assert "[attachment notes.txt (text/plain) begins]\nremember the milk\n[attachment notes.txt ends]" in joined
    assert "[attachment a.zip (application/zip, 4 B) could not be passed to the model" in joined
    assert images == ["data:image/png;base64," + base64.b64encode(PNG).decode()]
    # Nothing at any level may carry the URL: the SDK's request-body debug dump is silenced in attachments.py.
    joined_logs = "\n".join(r.getMessage() for r in caplog.records)
    assert "sig-secret" not in joined_logs
