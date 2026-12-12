"""Makes a user message's file parts something the model wrapper can carry, and never drops one silently.

kagent-adk's OpenAI wrapper forwards only text and inline *image* parts of a message. Files the backend sends by
presigned URL (large ones) and non-image files would vanish without a trace. Before the run, every file part is
turned into either an inline image part, a framed text part (text-like files and PDF text), or, when that is not
possible, a short text note plus a structured warning for the caller.

A presigned URL is a bearer capability: it is never logged or put in a note or warning. Fetches are limited to
the configured attachment origins (the store the backend presigns against), never follow redirects, and are
capped in size and time.
"""

from __future__ import annotations

import asyncio
import io
import logging
import mimetypes
import os
from dataclasses import dataclass

import httpx
from a2a.types import Message, Part

from .errors import ATTACHMENT_UNSUPPORTED, HarnessError
from .settings import Settings, attachment_origin

logger = logging.getLogger(__name__)

# httpx logs every request line, URL included, at INFO. The URL is a credential, so keep that logger quiet.
logging.getLogger("httpx").setLevel(logging.WARNING)
# The a2a SDK dumps every incoming request body at DEBUG, presigned URLs included. Keep that quiet at any log level.
logging.getLogger("a2a.server.routes.jsonrpc_dispatcher").setLevel(logging.INFO)

_TEXT_MIME_TYPES = frozenset(
    {
        "application/json",
        "application/x-ndjson",
        "application/yaml",
        "application/x-yaml",
        "application/xml",
        "application/toml",
        "application/csv",
        "application/javascript",
        "application/x-javascript",
        "application/typescript",
        "application/sql",
        "application/x-sh",
        "application/x-httpd-php",
        "application/x-latex",
        "application/x-tex",
        "image/svg+xml",  # an image to a browser, but only text to the model APIs
    }
)
_TEXT_SUFFIXES = ("+json", "+xml", "+yaml")
_TEXT_EXTENSIONS = frozenset(
    ".txt .md .markdown .rst .csv .tsv .json .jsonl .ndjson .yaml .yml .toml .ini .cfg .conf .env .xml .html .htm "
    ".svg .css .scss .log .sql .sh .bash .zsh .fish .ps1 .bat .py .pyi .js .mjs .cjs .jsx .ts .tsx .go .rs .java "
    ".kt .scala .c .h .cc .cpp .hpp .cs .rb .php .swift .m .lua .pl .r .dart .vue .svelte .tf .hcl .proto .gradle "
    ".dockerfile .tex .diff .patch .gitignore .mod .sum .lock".split()
)
_GENERIC_TYPES = frozenset({"", "application/octet-stream", "binary/octet-stream"})
_PDF = "application/pdf"


@dataclass(frozen=True)
class _File:
    name: str
    mime: str
    data: bytes


class _Unsupported(Exception):
    """Why an attachment cannot be passed. The text goes into the note and the warning; it never has a URL."""


async def normalize_message(
    message: Message, settings: Settings, client: httpx.AsyncClient | None = None
) -> list[HarnessError]:
    """Replace the file parts of `message` in place; returns one warning per attachment that could not be passed."""
    if not any(part.HasField("url") or part.HasField("raw") for part in message.parts):
        return []
    own = client is None
    http = client or httpx.AsyncClient(
        timeout=httpx.Timeout(settings.attachment_fetch_timeout_seconds, connect=5.0), follow_redirects=False
    )
    parts: list[Part] = []
    warnings: list[HarnessError] = []
    try:
        for part in message.parts:
            if not (part.HasField("url") or part.HasField("raw")):
                parts.append(part)
                continue
            name = _clean_name(part.filename) or "unnamed"
            declared = _mime(part.media_type)
            try:
                file = await _load(part, name, declared, settings, http)
                parts.append(await _convert(file, settings))
            except _Unsupported as reason:
                note = _note(name, declared, len(part.raw) if part.HasField("raw") else None, str(reason))
                logger.info("attachment not passed to the model: %s", reason)
                parts.append(Part(text=note))
                warnings.append(HarnessError(ATTACHMENT_UNSUPPORTED, note))
    finally:
        if own:
            await http.aclose()
    del message.parts[:]
    message.parts.extend(parts)
    return warnings


async def _load(part: Part, name: str, declared: str, settings: Settings, http: httpx.AsyncClient) -> _File:
    limit = settings.attachment_max_bytes
    if part.HasField("raw"):
        if len(part.raw) > limit:
            raise _Unsupported(f"it is larger than the {_size(limit)} limit")
        data = bytes(part.raw)
    else:
        data = await _fetch(part.url, http, limit, settings.attachment_allowed_origins)
    return _File(name=name, mime=declared or _guess(name), data=data)


async def _fetch(url: str, http: httpx.AsyncClient, limit: int, origins: frozenset[str]) -> bytes:
    """GET a presigned URL, refusing bodies over `limit`. Failures name the cause but never carry the URL."""
    try:
        parsed = httpx.URL(url)
    except Exception:
        raise _Unsupported("its address is not a usable URL") from None
    if parsed.scheme not in ("http", "https"):
        raise _Unsupported("its address is not an http(s) URL")
    if origins and attachment_origin(parsed) not in origins:
        raise _Unsupported("its address is not an allowed attachment origin")
    try:
        async with http.stream("GET", url) as response:
            if response.status_code != 200:  # also refuses redirects, even on a client that would follow them
                raise _Unsupported(f"downloading it failed with HTTP {response.status_code}")
            declared = response.headers.get("content-length", "")
            if declared.isdigit() and int(declared) > limit:
                raise _Unsupported(f"it is larger than the {_size(limit)} limit")
            body = bytearray()
            async for chunk in response.aiter_bytes():
                body += chunk
                if len(body) > limit:
                    raise _Unsupported(f"it is larger than the {_size(limit)} limit")
            return bytes(body)
    except _Unsupported:
        raise
    except httpx.TimeoutException:
        raise _Unsupported("downloading it timed out") from None
    except httpx.HTTPError as error:  # str(error) can carry the URL
        raise _Unsupported(f"downloading it failed ({type(error).__name__})") from None
    except Exception as error:  # e.g. InvalidURL is not an HTTPError; nothing else may escape with the URL
        raise _Unsupported(f"downloading it failed ({type(error).__name__})") from None


async def _convert(file: _File, settings: Settings) -> Part:
    mime = file.mime
    if mime.startswith("image/") and mime not in _TEXT_MIME_TYPES:
        return Part(raw=file.data, media_type=mime, filename=file.name)
    if mime == _PDF or (mime in _GENERIC_TYPES and file.data.startswith(b"%PDF-")):
        text = await asyncio.to_thread(_pdf_text, file.data, settings.attachment_text_chars)
        return Part(text=_frame(file, _PDF, text, settings.attachment_text_chars))
    if _is_text(file):
        if b"\x00" in file.data[:8192]:
            raise _Unsupported("it is binary, not text")
        text = file.data.decode("utf-8", errors="replace")
        return Part(text=_frame(file, mime or "text/plain", text, settings.attachment_text_chars))
    raise _Unsupported("this file type is not supported (images, PDFs and text files are)")


def _pdf_text(data: bytes, max_chars: int) -> str:
    from pypdf import PdfReader  # imported here: only PDFs need it, and it is a sizeable import

    try:
        reader = PdfReader(io.BytesIO(data))
        if reader.is_encrypted:
            raise _Unsupported("the PDF is password-protected")
        chunks: list[str] = []
        total = 0
        for page in reader.pages:
            chunk = page.extract_text() or ""
            chunks.append(chunk)
            total += len(chunk)
            if total > max_chars:
                break
    except _Unsupported:
        raise
    except Exception:
        raise _Unsupported("it could not be read as a PDF") from None
    text = "\n\n".join(chunks).strip()
    if not text:
        raise _Unsupported("the PDF has no extractable text (a scan?)")
    return text


def _is_text(file: _File) -> bool:
    mime = file.mime
    if mime.startswith("text/") or mime in _TEXT_MIME_TYPES or mime.endswith(_TEXT_SUFFIXES):
        return True
    extension = os.path.splitext(file.name.lower())[1] or file.name.lower()
    return mime in _GENERIC_TYPES and extension in _TEXT_EXTENSIONS


def _frame(file: _File, mime: str, text: str, max_chars: int) -> str:
    cut = len(text) > max_chars
    body = text[:max_chars] + (f"\n[... cut after {max_chars} characters]" if cut else "")
    return f"[attachment {file.name} ({mime}) begins]\n{body}\n[attachment {file.name} ends]"


def _note(name: str, mime: str, size: int | None, reason: str) -> str:
    return (
        f"[attachment {name} ({mime or 'unknown type'}, {_size(size) if size is not None else 'unknown size'}) "
        f"could not be passed to the model: {reason}]"
    )


def _mime(value: str) -> str:
    return value.split(";", 1)[0].strip().lower()


def _guess(name: str) -> str:
    return mimetypes.guess_type(name)[0] or ""


def _clean_name(name: str) -> str:
    return "".join(c for c in name if c.isprintable())[:200].strip()


def _size(n: int) -> str:
    for unit, scale in (("MiB", 1 << 20), ("KiB", 1 << 10)):
        if n >= scale:
            return f"{n / scale:.1f} {unit}"
    return f"{n} B"
