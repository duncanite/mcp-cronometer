# mcp-cronometer

A [Model Context Protocol](https://modelcontextprotocol.io/) server for the
[Cronometer](https://cronometer.com/) nutrition tracker. The repository holds
the client of Cronometer's API so far, `cronometer`, and no server yet:
[docs/design.md](docs/design.md) says what that client is built on.

## Developing

Every workflow runs through `just`: `just lint`, `just test`, `just fix`;
`just --list` shows the rest. The contributor rules are in `AGENTS.md`.
