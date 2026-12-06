# mcp-cronometer

A [Model Context Protocol](https://modelcontextprotocol.io/) server for the
[Cronometer](https://cronometer.com/) nutrition tracker: it gives Claude one
person's diary, with its foods, exercises, notes and biometrics, Cronometer's
food database, the foods and recipes they make of their own, what they
consumed of each nutrient, their targets, and their fasts.

It talks to the API Cronometer's mobile application uses. Cronometer does not
publish that API, and nothing here was checked against Cronometer's servers:
[docs/design.md](docs/design.md) says where each rule comes from.

## The tools

| Tool | Does |
|---|---|
| `diary` | A day of the diary: its entries with what each holds, the diary groups, and the day's energy. |
| `nutrition` | What was consumed on a day of every nutrient the account tracks. |
| `search_foods` | Search Cronometer's foods, the account's own among them, best match first. |
| `recent_foods` | The foods the account logged lately, the latest first, each with the serving last chosen of it. |
| `frequent_foods` | The foods the account logs most often, the most often first, each with the serving last chosen of it. |
| `food` | A food's measures and nutrients. |
| `add_custom_food` | Make a food of the account's own from what its label says one serving holds. Answers with the food as `food` does. |
| `update_custom_food` | Change a food the account made: its name, its serving, what a serving holds, its barcodes. Every diary entry that has the food follows. |
| `delete_custom_food` | Retire a food the account made: it leaves the searches, and stays in the diary entries that have it. |
| `add_recipe` | Make a recipe of the account's own from foods and their weights: it holds what they hold. Answers with the recipe as `food` does. |
| `update_recipe` | Change a recipe the account made: its name, its ingredients, its serving, its notes. Every diary entry that has the recipe follows. |
| `import_recipe` | Have Cronometer read ingredients written as one would write them, match each line to a food and a weight, and make a recipe of those it matched. Its matches are guesses: show them. |
| `delete_recipe` | Retire a recipe or a saved meal the account made, which keeps the diary entries that have it; or delete it forever, and those entries with it. |
| `add_entry` | Log an amount of a food in the diary. |
| `update_entry` | Change a food entry's amount or measure, or move it to another diary group. |
| `add_note` | Write a note in a day of the diary. |
| `update_note` | Replace the text of a note of the diary. |
| `set_day_complete` | Mark a day of the diary as complete, or as not complete. |
| `copy_day` | Add a day's entries to another day of the diary. What that day already has stays: copying twice logs everything twice. |
| `search_activities` | Search the activities an exercise can be logged as, by words of their name. |
| `add_exercise` | Log an exercise in the diary, with the energy it burned. |
| `biometric_metrics` | What an account can measure of its body, weight and body fat among them, each with its units. |
| `biometrics` | The readings of one biometric from a day to another. |
| `add_biometric` | Record a reading of a biometric in the diary. |
| `targets` | What the account aims at: its targets of protein, carbohydrates and fat, in grams or as shares of energy, its weight goal, and its target of every nutrient. |
| `set_macro_targets` | Set the account's targets in grams of protein, fat and net carbohydrates, its weight goal a week, or its sodium. |
| `set_macro_split` | Set the shares of the day's energy the account aims to take from protein, carbohydrates and fat. |
| `fasts` | The account's fasts from a day to another. |
| `fasting_stats` | What Cronometer sums the account's fasts up as. |
| `remove_entries` | Remove entries of any kind from a day of the diary: all of those named, or none. |

An exercise is logged with the energy it burned, which Cronometer
is not asked to work out, and takes the account's weight: an account that
has none in Cronometer is refused.

## Installing it in Claude Desktop

The server is a Claude Desktop extension for macOS on Apple silicon, one
`.mcpb` file. An Intel Mac is not supported.

A release has it as `mcp-cronometer_<version>_darwin_arm64.mcpb`, on the
[releases page](https://github.com/duncanite/mcp-cronometer/releases). The
server in it is signed with a Developer ID and notarized by Apple, and the
file is attested as built by the release workflow from the tag:

```
gh attestation verify mcp-cronometer_<version>_darwin_arm64.mcpb \
  --repo duncanite/mcp-cronometer --source-ref refs/tags/v<version> \
  --signer-workflow farcloser/limen/.github/workflows/limen-release-apple.yaml
```

From the source, on the Mac it is for:

```
just package
```

writes `.build/assets/mcp-cronometer_0.0.0_darwin_arm64.mcpb`, the same
extension signed ad hoc.

Opening the file with Claude Desktop installs it and asks for:

- the account's **email** and **password**. Claude Desktop keeps the
  password in the system keychain and hands both to the server each time it
  starts it. The server keeps them in memory, logs in at the first tool call,
  and writes nothing to disk;
- optionally, a **telemetry endpoint**: the https URL of an OTLP/HTTP
  receiver for the server's logs and crash reports, one that takes TLS 1.3
  with a post-quantum hybrid key exchange. They say which tool was
  called, how the call ended and how long it took, and nothing of the
  account's data. With none, nothing is sent. With one, the server runs as
  two processes, the second there to report a crash of the first, and both
  have the email and the password in their environment for as long as the
  server runs.

An account with two-factor authentication on is not supported: the server
logs in unattended, and would have to hold the secret the codes are made
from.

## Running it without Claude Desktop

`mcp-cronometer` serves MCP on its standard input and output. The account is
`CRONOMETER_EMAIL` and `CRONOMETER_PASSWORD` in its environment, and the
telemetry endpoint `MCP_CRONOMETER_OTLP_ENDPOINT`. Its logs go to standard
error.

## Developing

Every workflow runs through `just`: `just lint`, `just test`, `just fix`;
`just --list` shows the rest. The contributor rules are in `AGENTS.md`.
