# S8 run summary (2026-12-12/13, admin@home)

Users: alice sub=6c8e7ba4-5055-4014-886b-efa62dad9990 (stub hash 8a29c295ec125b1e, HAS model.deepseek-v4.1-flash)
       bob   sub=b050cd1a-1473-4c08-85ba-df67155f5dd9 (stub hash bfd6b93b74867ac7, NO model role)
Tokens: password grant via public client spike-s8-frontend, aud=[agentgateway, account], lifetime 300s (realm default).

| # | Path | Agent | User | Result |
|---|------|-------|------|--------|
| 1 | port-forward controller:8083 | spike-s8-lead (stub member) | alice | COMPLETED; stub saw alice hash on BOTH spike-s8-lead and spike-s8-member model calls |
| 2 | port-forward | spike-s8-real (real deepseek-v4.1-flash member) | alice | COMPLETED, artifact "S8 REAL MEMBER COMPLETE." — real model accepted the member call |
| 3 | port-forward | spike-s8-real | bob | FAILED at member step; GetTask status message: "agent run failed: OpenAI chat completion request failed: OpenAI API error: 403 Forbidden" |
| 4 | https://a2a-gw.home.mirceanton.com/spike-s8-a2a/... (own route+backend+passthrough policy, jwt Strict) | spike-s8-lead | alice | COMPLETED; stub again saw alice hash on lead AND member calls |

Task ids: 1) 01a26c3a-4d3f-70d9-af69-5f44bea47d24  2) 01a26c3a-8061-7ce5-be02-f4caa5f2e1e1
          3) 01a26c3a-9ff4-7cc2-9b9d-8dc674d96edb  4) 01a26c3b-cd69-7664-bbb0-faf146909884

Neither scratch agent has a KeycloakClient, apiKeySecret or any agent-owned model credential
(tokenPassthrough is mutually exclusive with apiKeySecret). The only identity available to the
member's model call was the caller's bearer. Run 2 vs 3 differ ONLY in the caller's model role.
