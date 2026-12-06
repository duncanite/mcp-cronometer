# Design

What mcp-cronometer is built on, where each rule of Cronometer's API comes
from, and what was not verified.

## The source of the contract

Cronometer publishes no API. Its mobile application talks to
`https://mobile.cronometer.com`, and what is known of that conversation here
comes from one place: the code and the tests of
[rwestergren/cronometer-api-mcp](https://github.com/rwestergren/cronometer-api-mcp)
(MIT), read at commit `8a1c44268bea592c06595bf15414b09a58f45241`. Its authors
captured the application's traffic and tried the routes against the live API.
Below, `client.py` and `server.py` are that repository's
`src/cronometer_api_mcp/` files and `test_client.py` its `tests/` file, at that
commit.

**Nothing here was checked against Cronometer's servers**, for want of an
account, but for one thing, its TLS (probed on 2026-12-05 with go-xhttp at
each pair of its levels): the host takes TLS 1.3 with the post-quantum hybrid
key exchange on P-384, `SecP384r1MLKEM1024`, alone, and every certificate of
its chain, the root's included, has an RSA key of 2048 bits. Its offer moves:
on 2026-12-01 it ended a handshake that offered hybrid exchanges alone.

The API is not ours and is not documented: it may change, or refuse a client
that is not the application, with no notice.

## The rules

| Rule | Source |
|---|---|
| Two protocols. The first is `POST /api/v2/<route>`, a JSON body labelled `text/plain; charset=utf-8`, the session in the body's `auth` object. The second is REST under `/api/v3/user/<user id>`, the session in an `x-crono-session` header. | `client.py` 234-242, 458-541 |
| `auth` is `userId`, `token`, `api` 3, `os` "Android", `build` "2807", `flavour` "free"; `userId` and `token` are null at login. The second protocol sends `x-crono-app-os`, `x-crono-app-build-number` and `x-crono-app-version`. | `client.py` 65-70, 431-436, 498-506 |
| `POST /api/v2/login` takes `email`, `password`, `timezone`, `userCode`, `build`, `device`, `firebaseToken`, `features`, `auth`, `lastSeen`, `config`. Its answer has `id`, `sessionKey` and `timezone`, an IANA name or null. | `client.py` 348-415, 274-281 |
| A `timezone` that is not null at login is written into the account. | `client.py` 359-367 |
| An account with two-factor authentication answers `error` "TOTP_CODE_REQUIRED" to a login with no `userCode`. | `client.py` 393-399 |
| The login route is rate limited per account. | `client.py` 55-57 |
| A failure may come under HTTP 200, as `result` "FAIL" with an `error`. A session the API no longer knows is `error` "Token Authorization failed". | `client.py` 486-494, `test_client.py` 19-20 |
| A day is written with no leading zero, `2026-1-2`; a time likewise, `8:5:0`. | `client.py` 623-629, 1664 |
| `find_food` takes `query`, `tab` "ALL", `sources` ["All"] and a `config`; its answer has `foods`, each with `id`, `name`, `source`, `measureId`, `measureDisplayName`. | `client.py` 635-655, `server.py` 878-890 |
| `get_recent_foods` answers `servings`, the foods the account logged lately, the oldest first, each a `count` that ranks how often it is logged, the `food` whole, and the `serving` last chosen of it, with `measureId` and `grams`. The list has been seen to hold fifty foods at most; it takes no dates and no page. | `client.py` 657-678, `test_recent_foods.py` 14-47, `server.py` 803-826 |
| `get_foods` takes `ids`; its answer has `foods`, each with `id`, `name`, `source`, `defaultMeasureId`, `measures` (`id`, `name`, `type`, `amount`, `value`) and `nutrients` (`id`, `amount`). | `client.py` 700-716, 2312-2333 |
| `get_food` takes an `id` and answers that food whole: with what `get_foods` gives, `owner`, `retired`, `barcodes`, `translations`, each with a `name`, `ingredients` for a food made of others, and `messages`, which are no part of the food. A food the account made has `source` "Custom", a recipe as well. | `client.py` 684-698, 881-904, `test_custom_food_edit.py` 24-92 |
| `add_food` takes `data`, a food. With `id` 0 it makes one: `name`, `measures`, each with `id` 0, `name`, `value`, its grams, `amount` 1 and `type` "Weight", the first of them the one the food proposes, `nutrients` for 100 grams, `barcodes`, `labelType` "AMERICAN_2016", `category` 0, `defaultMeasureId` 0, `properties`, `foodTags`, and `owner`, `retired`, `source`, `comments` and `alternateId` null. With the id of a food of the account's it takes that food's place, whole. Its answer has the food's `id`. | `client.py` 801-851, 857-871 |
| Beside the nutrients a food is given, the application keeps protein, fat and carbohydrates a second time as -203, -204 and -205, alcohol as -221, and the carbohydrates that are no fiber as -1205. It keeps a custom food's nutrients to the hundredth. | `client.py` 768-786, 1049-1057 |
| A measure is `amount` of its `name`, weighing `value` grams in all. Cronometer takes how many a new measure is off the front of its name ("10 pieces"), and not off a measure it already has. The application shows a measure of type "Atomic" as that many of its name, and one of type "Weight" by its amount as a weight. | `client.py` 942-950, 966-977, 1002-1012 |
| A barcode is kept as its digits, as `get_food` gives a branded food's. | `barcode.py` 6-16 |
| A recipe is a food with `ingredients`, each with `id` 0, `foodId`, `measureId`, the measure its amount is shown in, `translationId`, the first of the ingredient's `translations`, and `grams` and `value`, its weight. It is made as a food is, with a measure named "full recipe" that weighs what the ingredients do, `comments` for its notes and `properties` of `advancedServingSize` "false". Cronometer keeps the `nutrients` it is sent and works out none: 100 grams of a recipe hold what its ingredients hold, to the millionth. | `client.py` 1145-1251, 1372-1444, 3072-3094 |
| A recipe whose measures are of type "Recipe" is counted in servings; a saved meal is a recipe with `meal` true. | `client.py` 1161-1166, 1309-1322 |
| `del_food` takes an `id` and deletes that food of the account's, and every diary entry that has it; with `retire` true it retires the food, which the diary keeps. `delete_recent_foods` takes `servingFoodIds` and `config.call_version` 2, and takes those foods out of the ones logged lately, as the application does of a recipe it deleted. | `client.py` 1079-1139 |
| `import_recipe` takes `url`, empty for a text, `ingredients`, the text, a line an ingredient, and `enable_async` true. It answers a job: `id`, `isError`, `progress`, `message`, and, once read, `result`. `poll_async_result` takes `futureId`, that id, and `resultType` "recipe", and answers the job again; a short list is read by the first answer. A job at `progress` 100 has nothing more to do. The `result` has `recipe`, with the `name` Cronometer proposes, and `entries`, each `rawIngredientImport`, the line, `description`, `ingredient`, with `foodId`, `measureId` and `grams`, `servingSizeMatchFound`, and `topKFoodIds`, the foods considered. | `client.py` 1450-1626, `test_client.py` 523-600 |
| A food's nutrients are for 100 grams. Under a measure of type "Recipe" they are for one serving, and a diary entry's `grams` is then a number of servings. | `client.py` 2341-2351 |
| `get_nutrients` takes a `day`; its answer has `nutrients`, the account's catalogue: `id`, `name`, `unit`, `category`. Energy is 208, protein 203, carbohydrates 205, fat 204. | `client.py` 2118-2139, 73-88 |
| `get_diary` takes a `day`; its answer has `diary`, the entries, and `summary`, with the energy target at `macros.energy` and the energy consumed at `consumed.total`. | `client.py` 1920-1934, `server.py` 384-393 |
| An entry has a `type`: "Serving", "Exercise", "Note" or "Biometric", its id in `servingId`, `exerciseId`, `noteId` or `biometricId`, and its `day`, written `2026-01-02` there, with the zeros a request leaves out. A serving has `foodId`, `measureId`, `grams` and `order`; a note `text`; an exercise `activityId`, `minutes` and `calories`, negative; a biometric `metricId`, `unitId` and `amount`. | `client.py` 3100-3112, 1669-1682, 2925-2937, 3020-3036, `test_diary_delete.py` 52-87 |
| An entry's group is `order >> 16`; the low 16 bits order it within the group. | `client.py` 1670, 1770-1779 |
| The groups' names are the profile preferences `DG01` to `DG08`, group 0 to 7, each with a `DGnnON` that says whether it is shown. `get_profile` gives `prefs` as a list of one-key objects. An account that set none has Uncategorized, Breakfast, Lunch, Dinner, Snacks shown and three more hidden. | `client.py` 2584-2625, 153-162 |
| `add_serving` takes a `serving` and `config.call_version` 2; its answer has the new serving's `id`. | `client.py` 1669-1697 |
| `edit_serving` takes the serving whole, as `get_diary` gave it, with what changed; its answer has the serving's `id`. A new `order` moves it. | `client.py` 1708-1786 |
| A note is written by `POST /photoupload`, the route a diary's photos go to: a multipart form of `action` "diaryImage", `sessionKey`, `noteId` ("0" for a new note), `day`, `order`, `deleteExistingPhoto` ("true" for a new note, "false" otherwise), `noteText`, and `time` (`08:05:00`, in full) and `offset`, the minutes the account's time zone is ahead of UTC then. Its answer is the note as kept, with its `noteId`. It refuses under `result` "FAIL" or "FAILURE", a session it no longer knows with the same `error` as the first protocol. | `client.py` 1792-1914, `test_notes.py` 60-80, 126-140, 176-181, 193-197 |
| A note in the diary has `text`, `day` (written `2026-01-02` there), `order`, and `time` and `offset` when it was given them. A change that does not send them back loses them. | `client.py` 1831-1853, `test_notes.py` 126-158 |
| `set_complete` takes a `day` and `complete`, true or false. | `client.py` 1999-2016 |
| `copy` takes `from` and `to`, two days, and `diaryGroupNumber`, null for every group; it adds the first day's entries to the second and removes none. | `client.py` 2022-2052, `server.py` 625-630 |
| The activities an exercise is logged as are two catalogues whose ids do not meet: `get_activity_forest` answers `activitiesMap`, an object of activities by id, each with `id` and `name`, and `all_legacy_activities` answers `activities`, a list of the same. | `client.py` 2961-2984, `test_exercise.py` 12-28 |
| `add_exercise` takes an `exercise`: `exerciseId` null, `type` "Exercise", `activityId`, `activitySpecId` null, `minutes`, `calories`, negative, `calorieOverride`, true for an energy the caller gives, `weight`, the body weight in pounds, which the route requires, `day`, `order`, `userId`, and `name`, `meta`, `externalId` and `source` null. Its answer has the new exercise's `id`. The weight is the profile preference `weightInKG`. | `client.py` 2986-3064, `test_exercise.py` 31-66 |
| `get_metrics` answers `metrics`, what an account can measure: each with `id`, `name` and `units`, a list of `id` and `name`. | `client.py` 2842-2855, `server.py` 1519-1533 |
| `get_biometrics` takes `metricId`, `unitId`, `start` and `end`, two days; its answer has `data`, a reading a day, `day` (written `2026-01-02`) and `value`, the average of a day that has several. | `client.py` 2857-2896, 2915-2917 |
| `add_biometric` takes a `biometric`: `biometricId` 0, `type` "Biometric", `metricId`, `unitId`, `amount`, `day`, `order` 1, `userId`, and `meta`, `externalId` and `source` null. Its answer has the new reading's `id`. | `client.py` 2898-2955, `test_biometrics_write.py` 16-37 |
| An account sets its targets of protein, carbohydrates and fat in one of several ways, the profile preference `macroIndex`: "0" is in grams, "6" as ratios. In grams, they are the preferences `targets.fixed.protein`, `targets.fixed.fats` and `targets.fixed.net.carbs`, each with a twin of the same value under its name and `.max`. As ratios, they are `macroProtein`, `macroCarbs` and `macroLipids`, which need not add up to 100. `weightGoal` is the weight to gain a week, negative to lose, in `weightUnit`: Cronometer works the day's energy target out from it, and keeps none. | `client.py` 139-150, 2426-2459, 2519-2527, 2779-2784, `macro.py` 5-27, `test_macro_targets.py` 16-29 |
| `set_pref` takes a `key` and `val`, a preference as text, a number with its decimal ("151.0"); it answers `result` "SUCCESS". | `client.py` 2547-2563, 2728-2736 |
| `get_targets` answers `targets`, what the account aims at by nutrient: `id`, `min`, `max`, `vis` and `custom`. `edit_target` takes one whole, `id`, `min`, `max`, `vis`, and `cus` where the answer says `custom`; a field left out is cleared. It answers `result` "SUCCESS". The targets in grams are kept there too, for protein (203), fat (204) and net carbohydrates (-1205), least and most the same: the two places are written apart. Sodium (307) is kept there alone. | `client.py` 2399-2424, 146-150, 2472-2479, `test_macro_targets.py` 32-41 |
| `get_macro_schedules` and `get_macro_target_templates` answer which template of targets is in force on each day of the week, and the templates; `get_fasting_with_date_range` takes `start` and `end`, two days, and `get_fasting_stats` nothing. What the four answer is not known beyond that they answer. | `client.py` 2379-2397, 2803-2836 |
| `DELETE /api/v3/user/<id>/diary-entries` takes `diaryEntries`, the entries whole, an entry's `meta` as that object's text, and a note's or a biometric's id as `id` in place of `noteId` or `biometricId`; it answers 204. It has answered 204 and removed nothing, for an entry not in the shape it expects. | `client.py` 1940-1993, 3115-3130, `test_diary_delete.py` 90-108 |
| `get_nutrition_scores` takes `servingIds`, `startDay` and `endDay` "1900-1-1", `supplements` "true"; its answer has `scores`, and the one titled "All Targets" has a component for every nutrient the account tracks: `nutrientId`, `amount`. | `client.py` 2074-2116, 2162-2191 |

## What is built

- `cronometer`: the client. One `Client` an account, its session in memory
  alone, nothing read from the environment and nothing written to disk.
- `cronometer/cronometertest`: the API for tests, over the rules above.
- `internal/tools`: the MCP tools, added to a server for one `Client`.
- `cmd/mcp-cronometer`: the server over standard input and output, for an
  application that starts it for one user.

## Decisions

- **The session is never stored.** A program logs in at its first call, and
  again when Cronometer forgets the session. The proof of concept keeps the
  session in a file to spare the rate-limited login route across short runs; a
  server that an application keeps running for a user logs in once a run.
- **A refused login is final for a `Client`.** The same credentials would be
  refused again, on a route that is rate limited: nothing more is sent, and
  every call returns the refusal.
- **Only the session's own refusal logs in again.** The proof of concept logs
  in again on any failure answered under HTTP 200; here it is the one `error`
  the rule names, and HTTP 401 and 403, on the route a note is written
  through as on the others.
- **A read that failed is sent again; a change is sent once.** Every route
  but one is a POST, a read as a change, so no transport can tell the two
  apart. The client says of each request that reads the account and changes
  nothing of it that it may be sent twice, by the rule `net/http` has for
  that: an `Idempotency-Key` header with no value, of which nothing is sent.
  The program's transport is go-xhttp's `retry`. Such a request is sent
  again when it failed or the host could not answer it, three times at
  most, after waits that double from half a second, and a `Retry-After` is
  obeyed up to five seconds: a person waits on the answer. A request that
  changes the account is sent again only when no connection was made, the
  login among them, on a route that is rate limited: what Cronometer does
  of a change sent twice is not known, and an entry logged twice is worse
  than an error. The reading of a recipe's ingredients is among the reads:
  Cronometer reads the list and keeps nothing of it, and the recipe is
  made by another request. The removal of a diary's entries is the one DELETE, which
  HTTP defines as a request that may be sent twice; it is read back either
  way. No pace is set between requests: no limit of the API's is known.
- **A change with no answer may be made.** A request that changes the
  account is sent once, so one whose answer is lost, that a server could
  not answer (HTTP 500 and above), or whose answer does not say the change
  was made, a success with no id for what was added, leaves the client not
  knowing whether Cronometer made it: the fake logs a serving and cuts the
  connection, and the day has the entry. That failure is `ErrUnconfirmed`,
  which a refusal by Cronometer, a request no connection was made for, one
  asked under a context that is done, which is not sent, and a read are
  not, of one request. A change that is read back, a removal or a target,
  says what it read. Shares are three changes, and go by what the account
  says after them, not by which request failed and how (below). A tool
  says with it that the change may be done, and
  to read what the account has before asking again: asked again as it is,
  a change that was made is made twice.
- **No two-factor authentication.** A program that logs in unattended would
  have to hold the secret the codes are derived from, beside the password.
- **A day is the account's.** Today is cut by the time zone the login gives,
  never by the machine's; an account with none has no today, and is asked for
  its days.
- **A removal is read back.** The route's 204 is not taken for a removal.
- **An entry is named by its kind and its id.** Cronometer gives a serving,
  an exercise, a note and a biometric each an id of its own, and nothing
  says two kinds never give the same number: an id alone could name two
  entries of a day. A tool writes a serving's id bare and any other behind
  its kind (`note:42`).
- **A diary group is always named.** The proof of concept picks a group by
  the hour when told none, among groups it expects to be named Breakfast,
  Lunch, Dinner and Snacks, and fails for an account that named them
  otherwise. Here a tool that puts an entry in a group is told which.
- **An exercise's energy is the caller's.** Cronometer works it out from
  the activity's data, the minutes and the weight; that data is not read
  here, so the energy is given, and sent as given.
- **A note takes the account's time zone.** It is stamped with the offset
  of its own day and time there; an account that has no time zone is sent
  no note.
- **No redirect is followed.** A login's body has the password and a
  removal's header the session: a redirect is a refusal, whatever client the
  program gave.
- **The application's identity is sent as the application sends it**, in one
  place (`cronometer/cronometer.go`). Which of it the API requires is not
  known.
- **A food's changes are made one at a time.** A change is the food read
  and sent back whole, so two that cross undo one another: a `Client` makes
  one at a time. A change made in the application at the same moment is
  out of its reach.
- **Only the account's own foods are changed**, and a recipe not as a food:
  what the route does of another's food is not known.
- **An ingredient has a weight.** A food counted in servings holds what
  one serving holds, and says nothing of what 100 grams of it hold: it is
  refused as an ingredient, where the proof of concept reads a serving's
  nutrients as 100 grams'.
- **A recipe is retired unless told otherwise.** Deleted, it takes with it
  every diary entry that has it; `delete_recipe` says so of `forever`.
- **An import's reading is given a minute.** Cronometer reads a list of
  ingredients in its own time. The client asks until it has what was read
  or its caller gives up, a quarter of a second after the first answer,
  then after twice as long each time, and every second at the least often;
  `import_recipe` gives the reading a minute, as the proof of concept does.
  The recipe it then makes is not under that minute: one cut short would be
  made and reported as not. Each ask is a read: one that fails is sent again
  as any read is, and the reading goes on.
- **A target that did not take is an error.** A target in grams is kept in
  two places, written one after the other, the preferences first; both are
  read back, as the proof of concept does, a number being the same number
  however Cronometer writes it back. What a call refuses, it refuses before
  it writes. A write that fails after others were made leaves the account
  between what it had and what was asked: the error says how many were
  made.
- **Shares are put back when one fails.** The three are set one after
  another, and read back. When one is refused, those set before it, and
  that one, which may have taken all the same, are set back to what they
  were, each that had a value, and the error says what the account then
  has, read from the account. That reading settles it: the failure is
  `ErrUnconfirmed` when the account could not be read, a refusal by
  Cronometer and a share not sent included, since those set before it may
  not have been set back, and is not when it was read, an answer lost
  included. A first share that was not sent is the one failure nothing is
  put back or read for: nothing was changed.
- **What a tool did is answered as done.** A tool that made a food, or set
  targets, reads them for its answer. When that reading fails, the answer
  is that it was done, with a warning: a refusal would have the food made
  twice, or the person told their targets were not set. The tools that set
  targets answer from the two places they wrote, and `targets` answers
  without the schedules or the templates when one cannot be read, and says
  so.
- **Four answers are given as they come.** The schedules and the templates
  of the targets, the fasts and their summary: the proof of concept passes
  them on unread, and no source says their shape. The tools give them as
  Cronometer does.
- **A barcode is checked.** Its last digit checks the others, so a digit
  misread off a label is refused and not kept as a code that never scans.
- **TLS is go-xhttp's `HybridP384` level, with keys at `AnyKeys`.** The
  first is the strictest key exchange there is, and the host accepts it. The
  second is the one level that takes the host's chain, of RSA keys of 2048
  bits. A host that stops offering that exchange is refused, and no tool
  answers until a release names a lower level.
- **The telemetry endpoint is reached at `AnyHybrid` with `AnyKeys`**: a
  post-quantum hybrid key exchange, any of Go's three, and whatever keys its
  chain has. It is the operator's receiver, not a host this server knows:
  go-xhttp's strictest levels, which its transport has unless told, leave
  out nearly every receiver there is. One that offers no hybrid exchange
  gets nothing, as before those levels had names.

## The release

A release is one file, the Claude Desktop extension, and its SBOM. It is
made by limen's Apple release lane (`.github/workflows/release.yaml`,
limen's `book/releasing.md`): the tag is the human's, signed; one job holds
the Developer ID and the notarization key, builds, signs and notarizes, and
publishes nothing; another holds neither, verifies what it was handed and
publishes it, signed keyless and attested.

- **The server is a bundle in the extension**, `server/mcp-cronometer.app`,
  and the manifest starts the binary in it by its path. A command-line
  binary can be notarized and cannot carry its ticket: a ticket is stapled
  to a bundle, a disk image or an installer package. In a bundle the server
  has its ticket with it, so macOS asks nobody when it first runs, and
  limen's recipes for a bundle (`apple-notarize`, `apple-verify-signed`,
  `apple-verify-notarized`) are used as they are. The bundle is never opened
  as an application, and says so (`LSBackgroundOnly`).
- **It is notarized, which limen's policy does not ask of a command-line
  binary.** The policy notarizes what a human installs and not a binary a
  tool fetches, since nothing evaluates that one. This binary is in a file a
  person downloads and opens. Whether macOS evaluates it when Claude Desktop
  starts it was not established: the Claude Desktop looked at (7.37095.0)
  neither is sandboxed nor declares `LSFileQuarantineEnabled`, which
  suggests that what it unpacks carries no quarantine attribute and that
  Gatekeeper is not asked, and no extension downloaded from a release was
  observed. Signed and notarized, the server runs either way, and also when
  a person unpacks the file and starts the server themselves.
- **Apple silicon alone.** darwin/arm64 is the one macOS platform the lint
  and the tests run for; the extension's manifest can name an operating
  system and not a processor, so an Intel Mac installs the extension and
  cannot start the server.
- **The extension is packed with zip.** Claude Desktop reads the file, and
  the bundle has nothing a zip loses, no link and no extended attribute:
  `verify-assets` checks the signature and the ticket of the bundle that
  comes out of the file, not of the one that went in.
- **The extension is not signed as an extension.** The MCPB format has a
  signature of its own, made with a certificate and a private key that
  would have to be kept. The release is signed keyless and attested, which
  names the workflow and the tag it was built from.
- **Every pull request packs the extension** as a release does, short of
  the identity, and runs goreleaser's dry run over it (`ci.yaml`,
  `package`): the release is not the first run of its own recipes.

## Toward a service

A service for several users, reached by Claude's mobile and web applications,
is a second command in this module, with nothing to undo in the first:

- a `Client` holds one account and no state of the process, so a service
  holds one a user;
- `tools.Add` adds the tools to an MCP server for one `Client`, and the MCP
  SDK's HTTP handler asks the program for the server of each session, so a
  service gives each user's session a server on that user's `Client`;
- what a service adds is its own: signing users in, keeping what it needs of
  each between runs, and a listener Claude's servers can reach.
