"""Regression guards for the sandbox start-up budget (Substrate gives the golden actor 30 s on 1 CPU under gVisor)."""

from __future__ import annotations

import subprocess
import sys
import textwrap

import pytest

from harness_generic_agent.startup import BootstrapPrefetch, process_age


def imported_after(code: str) -> set[str]:
    """Run `code` in a fresh interpreter and return the names of the top-level modules it left imported."""
    script = textwrap.dedent(code) + "\nimport sys; print(' '.join(sorted({m.split('.')[0] for m in sys.modules})))"
    out = subprocess.run([sys.executable, "-c", script], capture_output=True, text=True, check=True).stdout
    return set(out.split())


def test_entry_point_defers_the_heavy_imports() -> None:
    """`__main__` must start the revision fetch before importing the Kagent/ADK stack, so the two overlap."""
    loaded = imported_after("import harness_generic_agent.__main__")
    assert not {"kagent", "google", "anthropic", "openai", "pypdf"} & loaded


def test_app_does_not_import_pypdf() -> None:
    """PDF extraction is only needed when a PDF arrives; its import must stay inside that code path."""
    assert "pypdf" not in imported_after("import harness_generic_agent.app")


def test_process_age_is_plausible() -> None:
    age = process_age()
    if age is None:
        pytest.skip("/proc is unavailable")
    assert 0 < age < 3600


def test_prefetch_reraises_the_failure_where_startup_can_fail(monkeypatch: pytest.MonkeyPatch, tmp_path) -> None:
    monkeypatch.delenv("KAGENT_BOOTSTRAP_JSON", raising=False)
    prefetch = BootstrapPrefetch(str(tmp_path)).start()
    with pytest.raises(KeyError):
        prefetch.wait()
