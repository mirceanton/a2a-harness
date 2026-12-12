"""Startup sequencing for the Kagent BYO harness (`harness-generic-agent serve`).

Substrate gives the golden actor 30 s to open `:8081/readyz`, on 1 CPU under gVisor. Importing the Kagent/ADK stack is
CPU- and syscall-bound and takes seconds there, while fetching the revision from the Kagent controller is network-
bound. They do not depend on each other, so the fetch starts first, in a thread, and overlaps the imports.

This module must stay light: importing it must not import `kagent.adk`, `google.adk` or the app (tests guard this).
"""

from __future__ import annotations

import logging
import os
import threading
import time

logger = logging.getLogger("harness_generic_agent.startup")


def process_age() -> float | None:
    """Seconds since this process started (so interpreter start-up counts), or None where /proc is unavailable."""
    try:
        with open("/proc/self/stat", "rb") as f:
            started_ticks = int(f.read().rsplit(b")", 1)[1].split()[19])  # field 22; the name (field 2) may hold spaces
        with open("/proc/uptime", "rb") as f:
            uptime = float(f.read().split()[0])
        return uptime - started_ticks / os.sysconf("SC_CLK_TCK")
    except (OSError, ValueError, IndexError):
        return None


def mark(phase: str) -> None:
    """Log a start-up phase with the process age, so a slow golden start shows where the time went."""
    age = process_age()
    logger.info("startup: %s%s", phase, f" (process age {age:.1f}s)" if age is not None else "")


class BootstrapPrefetch:
    """Runs kagent's `materialize_from_bootstrap` in a thread; `wait` joins it and re-raises its failure."""

    def __init__(self, config_dir: str) -> None:
        self._config_dir = config_dir
        self._error: BaseException | None = None
        self._thread = threading.Thread(target=self._run, name="bootstrap-prefetch", daemon=True)

    def start(self) -> BootstrapPrefetch:
        self._thread.start()
        return self

    def _run(self) -> None:
        began = time.monotonic()
        try:
            from kagent.core import materialize_from_bootstrap

            materialize_from_bootstrap(self._config_dir)
        except BaseException as error:  # re-raised in wait(), where startup can fail the way it always did
            self._error = error
            return
        mark(f"revision materialized in {time.monotonic() - began:.1f}s")

    def wait(self) -> None:
        self._thread.join()
        if self._error is not None:
            raise self._error
