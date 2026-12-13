"""RFC 8693 token exchange at Keycloak, as this agent's own confidential client (S5).

The user's token comes in with `aud` containing this agent's client id. The exchanged token has `sub` = the user,
`azp` = this agent's client, `aud` = the gateway and, through a hardcoded-claim mapper on the client, `act.sub` =
this agent. Keycloak refuses to exchange a token that already carries `act`, so the agent refuses first and only
ever exchanges the original user token.
"""

from __future__ import annotations

import asyncio
import base64
import hashlib
import json
import logging
import time
from collections import OrderedDict
from collections.abc import Callable
from dataclasses import dataclass
from typing import Any

import httpx

from .errors import DELEGATED_TOKEN_REFUSED, TOKEN_EXCHANGE_FAILED, UNAUTHENTICATED, HarnessError
from .settings import CLIENT_AUTH_EGRESS, EGRESS_PLACEHOLDER, Settings

logger = logging.getLogger(__name__)

_GRANT = "urn:ietf:params:oauth:grant-type:token-exchange"
_ACCESS_TOKEN = "urn:ietf:params:oauth:token-type:access_token"


def jwt_claims(token: str) -> dict[str, Any]:
    """The claims of a JWT, without verifying it. The gateway verifies; this only reads `act`."""
    try:
        payload = token.split(".")[1]
        claims = json.loads(base64.urlsafe_b64decode(payload + "=" * (-len(payload) % 4)))
    except (IndexError, ValueError):
        raise HarnessError(UNAUTHENTICATED, "the user token is not a JWT") from None
    if not isinstance(claims, dict):
        raise HarnessError(UNAUTHENTICATED, "the user token is not a JWT")
    return claims


@dataclass
class _Entry:
    token: str
    expires_at: float  # monotonic seconds
    lifetime: float = 0.0


class TokenExchanger:
    """Exchanges user tokens, caching each result while enough validity is left for a whole turn."""

    def __init__(
        self,
        settings: Settings,
        client: httpx.AsyncClient | None = None,
        clock: Callable[[], float] = time.monotonic,
    ) -> None:
        self._settings = settings
        self._clock = clock  # injectable so tests can age the cache without touching the process-wide clock
        self._client = client or httpx.AsyncClient(timeout=settings.exchange_timeout_seconds)
        self._cache: OrderedDict[str, _Entry] = OrderedDict()
        self._locks: dict[str, asyncio.Lock] = {}

    async def exchange(self, user_token: str) -> str:
        """Return a gateway token for the user. Never logs or returns the user token itself."""
        if "act" in jwt_claims(user_token):
            raise HarnessError(
                DELEGATED_TOKEN_REFUSED,
                "the user token already carries an `act` claim; only an original user token can be exchanged",
            )
        key = hashlib.sha256(user_token.encode()).hexdigest()
        if (token := self._cached(key)) is not None:
            return token
        lock = self._locks.setdefault(key, asyncio.Lock())
        try:
            async with lock:
                if (token := self._cached(key)) is not None:
                    return token  # another turn exchanged it while this one waited
                entry = await self._request(user_token)
                self._store(key, entry)
                return entry.token
        finally:
            if not lock.locked():
                self._locks.pop(key, None)

    def _cached(self, key: str) -> str | None:
        entry = self._cache.get(key)
        if entry is None:
            return None
        s = self._settings
        headroom = max(s.exchange_skew_seconds, min(s.exchange_min_remaining_seconds, entry.lifetime / 2))
        if entry.expires_at - headroom <= self._clock():
            del self._cache[key]
            return None
        self._cache.move_to_end(key)
        return entry.token

    def _store(self, key: str, entry: _Entry) -> None:
        self._cache[key] = entry
        now = self._clock()
        for stale in [k for k, e in self._cache.items() if e.expires_at <= now]:
            del self._cache[stale]
        while len(self._cache) > self._settings.exchange_cache_size:
            self._cache.popitem(last=False)

    async def _request(self, user_token: str) -> _Entry:
        s = self._settings
        form = {
            "grant_type": _GRANT,
            "subject_token": user_token,
            "subject_token_type": _ACCESS_TOKEN,
            "requested_token_type": _ACCESS_TOKEN,
            "audience": s.gateway_audience,
        }
        headers = {}
        if s.client_auth == CLIENT_AUTH_EGRESS:
            # The sandbox's egress gateway swaps this placeholder for `Basic base64(client_id:client_secret)`.
            headers["Authorization"] = f"Basic {EGRESS_PLACEHOLDER}"
        else:
            form["client_id"] = s.client_id
            form["client_secret"] = s.client_secret
        try:
            response = await self._client.post(s.token_url, data=form, headers=headers)
        except httpx.HTTPError as error:
            logger.warning("token exchange request failed: %s", type(error).__name__)
            raise HarnessError(TOKEN_EXCHANGE_FAILED, "the identity provider could not be reached") from None
        if response.status_code != 200:
            raise HarnessError(TOKEN_EXCHANGE_FAILED, _describe_failure(response))
        try:
            body = response.json()
            token = body["access_token"]
            lifetime = float(body.get("expires_in", 60))
        except (ValueError, KeyError, TypeError):
            raise HarnessError(TOKEN_EXCHANGE_FAILED, "the identity provider returned an unexpected response") from None
        return _Entry(token=token, expires_at=self._clock() + lifetime, lifetime=lifetime)

    async def aclose(self) -> None:
        await self._client.aclose()


def _describe_failure(response: httpx.Response) -> str:
    """Keycloak's error and description (for example 'Client is not within the token audience'), never a token."""
    try:
        body = response.json()
        error = str(body.get("error", ""))
        description = str(body.get("error_description", ""))
    except (ValueError, AttributeError):
        error = description = ""
    detail = ": ".join(part for part in (error, description) if part)
    return f"token exchange was refused ({response.status_code}){': ' + detail if detail else ''}"
