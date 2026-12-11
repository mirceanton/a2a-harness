"""Entry point: `harness-generic-agent serve` (Kagent BYO harness) or `harness-generic-agent local` (development)."""

from __future__ import annotations

import argparse

import uvicorn

from .app import build_local_app, serve_byo
from .exchange import TokenExchanger
from .settings import Settings


def main(argv: list[str] | None = None) -> None:
    parser = argparse.ArgumentParser(prog="harness-generic-agent", description=__doc__)
    parser.add_argument("mode", choices=["serve", "local"], help="serve: Kagent BYO harness; local: plain HTTP A2A")
    parser.add_argument("--host", default="0.0.0.0")
    parser.add_argument("--port", type=int, default=8080)
    parser.add_argument("--config-dir", default="/config", help="where Kagent materializes the revision (serve only)")
    args = parser.parse_args(argv)

    settings = Settings.from_env()
    if args.mode == "serve":
        serve_byo(settings, args.host, args.port, args.config_dir)
    else:
        uvicorn.run(build_local_app(settings, TokenExchanger(settings)), host=args.host, port=args.port)


if __name__ == "__main__":
    main()
