from __future__ import annotations

import asyncio
import logging
from dataclasses import replace

import pytest
from conftest import AGENT_CLIENT, make_settings, user_token
from mocks import FakeKeycloak, claims_of, serve

from harness_generic_agent.errors import HarnessError
from harness_generic_agent.exchange import TokenExchanger
from harness_generic_agent.settings import CLIENT_AUTH_EGRESS, EGRESS_PLACEHOLDER


@pytest.fixture
async def keycloak():
    fake = FakeKeycloak(client_id=AGENT_CLIENT)
    async with serve(fake.app()) as url:
        fake.url = url
        yield fake


def exchanger_for(keycloak, clock=None, **overrides) -> TokenExchanger:
    extra = {"clock": clock} if clock else {}
    return TokenExchanger(make_settings(keycloak.url, "http://unused", **overrides), **extra)


async def test_exchanged_token_names_the_user_and_this_agent(keycloak) -> None:
    token = await exchanger_for(keycloak).exchange(user_token("alice"))

    claims = claims_of(token)
    assert (claims["sub"], claims["azp"], claims["aud"], claims["act"]) == (
        "alice",
        AGENT_CLIENT,
        "agentgateway",
        {"sub": AGENT_CLIENT},
    )


async def test_secret_is_sent_in_the_form_or_left_to_the_egress_gateway(keycloak) -> None:
    await exchanger_for(keycloak).exchange(user_token("a"))
    await exchanger_for(keycloak, client_auth=CLIENT_AUTH_EGRESS, client_secret="").exchange(user_token("b"))

    in_form, placeholder = keycloak.requests
    assert in_form["form"]["client_secret"] == "s3cret" and in_form["authorization"] is None
    assert placeholder["authorization"] == f"Basic {EGRESS_PLACEHOLDER}"
    assert "client_secret" not in placeholder["form"] and "client_id" not in placeholder["form"]


async def test_one_exchange_serves_a_user_token_while_the_exchanged_one_has_headroom(keycloak) -> None:
    now = [1000.0]  # only the exchanger's clock moves; the event loop and the mock servers keep real time
    keycloak.lifetime = 1800
    exchanger = exchanger_for(keycloak, clock=lambda: now[0])  # min remaining 600s
    token = user_token("alice")

    first = await exchanger.exchange(token)
    now[0] += 1100  # 700s left: a whole capped turn still fits
    assert await exchanger.exchange(token) == first
    assert len(keycloak.requests) == 1
    now[0] += 150  # 550s left: under the headroom, a long turn could outlive it
    second = await exchanger.exchange(token)

    assert second != first and len(keycloak.requests) == 2
    assert await exchanger.exchange(user_token("bob")) != second  # another user never shares a cached token


async def test_short_lived_exchanged_tokens_still_cache_for_half_their_life(keycloak) -> None:
    now = [1000.0]
    keycloak.lifetime = 300  # the realm default: the 600s headroom is capped at half of this
    exchanger = exchanger_for(keycloak, clock=lambda: now[0])
    token = user_token("alice")

    first = await exchanger.exchange(token)
    now[0] += 100  # 200s left, more than 150s
    assert await exchanger.exchange(token) == first
    now[0] += 80  # 120s left
    assert await exchanger.exchange(token) != first


async def test_concurrent_turns_share_one_exchange(keycloak) -> None:
    exchanger = exchanger_for(keycloak)
    token = user_token()

    results = await asyncio.gather(*(exchanger.exchange(token) for _ in range(5)))

    assert len(set(results)) == 1 and len(keycloak.requests) == 1


async def test_cache_is_bounded(keycloak) -> None:
    exchanger = exchanger_for(keycloak, exchange_cache_size=2)
    for sub in ("a", "b", "c"):
        await exchanger.exchange(user_token(sub))
    await exchanger.exchange(user_token("a"))  # evicted: exchanged again

    assert len(keycloak.requests) == 4


async def test_token_with_act_is_refused_without_calling_keycloak(keycloak) -> None:
    with pytest.raises(HarnessError) as refused:
        await exchanger_for(keycloak).exchange(user_token(act={"sub": "another-agent"}))

    assert refused.value.code == "delegated_token_refused"
    assert not keycloak.requests


async def test_opaque_token_is_unauthenticated(keycloak) -> None:
    with pytest.raises(HarnessError) as refused:
        await exchanger_for(keycloak).exchange("not-a-jwt")

    assert refused.value.code == "unauthenticated" and not keycloak.requests


async def test_keycloak_refusal_and_outage(keycloak) -> None:
    keycloak.fail_with = (400, {"error": "invalid_request", "error_description": "Requested audience not available"})
    with pytest.raises(HarnessError, match="Requested audience not available") as refused:
        await exchanger_for(keycloak).exchange(user_token())
    assert refused.value.code == "token_exchange_failed"

    unreachable = TokenExchanger(replace(exchanger_for(keycloak)._settings, token_url="http://127.0.0.1:9/token"))
    with pytest.raises(HarnessError) as down:
        await unreachable.exchange(user_token())
    assert down.value.code == "token_exchange_failed"


async def test_tokens_are_never_logged_or_put_in_errors(keycloak, caplog) -> None:
    caplog.set_level(logging.DEBUG)
    token = user_token("alice")
    exchanged = await exchanger_for(keycloak).exchange(token)
    keycloak.fail_with = (403, {"error": "access_denied"})
    with pytest.raises(HarnessError) as refused:
        await exchanger_for(keycloak).exchange(user_token("bob"))

    assert token not in caplog.text and exchanged not in caplog.text
    assert "s3cret" not in caplog.text and "s3cret" not in str(refused.value)
