"""Generic chat agent: a Google ADK agent served over A2A as a Kagent BYO harness.

Each turn is configured by the caller (model, MCP servers, system prompt) through A2A message metadata and runs
as the calling user: the user's token is exchanged at Keycloak for one that names this agent, and that token is
sent on every AgentGateway call. See README.md for the contract.
"""
