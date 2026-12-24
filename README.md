# AI Hub Terminal

Run `ai-hub` in your project to chat with the coding assistants you already use. Type `/model` any time to switch accounts, models, or providers. Your conversation stays on screen.

For example, ask Codex to explain a change, then choose Antigravity and ask for a second opinion. AI Hub automatically shares recent messages when the selected provider needs them. Use `/new` to start with an empty conversation. Switch back to Codex to resume its thread when supported.

AI Hub is free and [MIT licensed](LICENSE). Your providers’ subscriptions, usage limits and charges still apply.

## Try this build

To try this version from source, install [Go 1.23 or newer](https://go.dev/dl/) and build from this folder.

```sh
go build -trimpath -o bin/ai-hub .
./bin/ai-hub
```

On Windows use `go build -trimpath -o bin/ai-hub.exe .` and run `.\bin\ai-hub.exe`. Install at least one supported coding CLI and make sure you can run it from the same terminal.

### Install the published version

With [Node.js](https://nodejs.org/) 18 or later, use npm or Yarn. The package ships native binaries for macOS, Windows and Linux on x64 and ARM64.

```sh
npm i -g ai-hub-terminal
ai-hub --version
ai-hub
```

Yarn Classic users can run `yarn global add ai-hub-terminal`. For a single session with modern Yarn, run `yarn dlx -p ai-hub-terminal ai-hub`.

## Your first session

Open AI Hub in a project you trust. It checks sign-ins in the background. A CLI can be installed and still have no connected account. In that case it stays out of the model list. If there are no confirmed accounts, select **Add account**.

1. Type part of the model name, provider, email or profile label. Use **↑** and **↓** to highlight a result.
2. Press **Enter** to select the model. If it reports reasoning options, choose a level in the next menu.
3. Your first selection becomes the default. Type your message and press **Enter** to send.

Type `/` for commands. Press **Esc** to go back from a picker. While the model works, a status appears below your message. Press **Ctrl+C** to cancel the turn and keep the draft. Use **PgUp**, **PgDn**, or **End** to review the conversation. Use `ai-hub --plain` for ordinary terminal scrollback, or set `NO_COLOR` to turn off color in the full-screen view.

If the provider confirms a usage limit before replying or running a tool, AI Hub checks for the next model with confirmed `medium` effort on the current account. Sending to another account requires confirmation. A successful fallback becomes the active model for the chat. Messages with attachments stay with the account you selected. If delivery is uncertain, AI Hub keeps the draft so you can check the provider session or project before retrying.

Long drafts wrap as you type. Use **Alt+Enter** to insert a newline, or **Shift+Enter** if your terminal forwards it. Pasting keeps the text in your draft until you press **Enter**. A paste over 1,000 characters appears as a single placeholder. Move just past it and press **Backspace** to remove the whole block.

When Codex App Server, Copilot, or another ACP provider asks to run a tool, AI Hub shows the request and the details the provider supplied. Choose **Allow once** to continue or **Decline** to skip that action. Providers still apply their own tool and filesystem permissions.

## Attach a file

Use `/attach path/to/file` or paste an existing image path. Image and text attachments appear above the composer. Press **Ctrl+O** to switch models while keeping the draft, or **Ctrl+R** to remove an attachment. Each draft accepts up to four files. Images are limited to 5 MiB each and UTF-8 text files to 128 KiB each.

Use `/paste-image` to attach a screenshot already on the clipboard. This uses the macOS or Windows clipboard, or `wl-paste` or `xclip` on Linux. If clipboard access is unavailable, save the screenshot and use `/attach`.

Press **Enter** to send the attachments with your message. You can also send them with an empty composer. Image uploads work with Codex App Server, Claude Code, and ACP providers that advertise image input. The transcript and saved history show attachment filenames. AI Hub sends attachment contents on the current turn, and the receiving provider may retain them in its own session.

## Plan work and check quota

With a compatible Codex or Antigravity CLI, open `/mode` or press **Shift+Tab** and choose **Plan**. AI Hub uses the provider's planning mode. Review the plan, choose **Default**, then send an implementation request when ready. The choice is saved per account in the chat.

Use `/usage` to read the active account's provider-reported quota. Codex and Antigravity may report shared limits, several reset windows, or no quota data for a particular account. The footer shows recent quota only when a reported limit can be associated with the active model or account.

## Chat commands

| Command | What it does |
| --- | --- |
| `/model` | Search reported models and switch the active model in this chat. |
| `/codex`, `/claude`, `/agy`, `/cursor`, `/copilot`, `/opencode` | Filter the list to a single provider. |
| `/effort` | Change reasoning for your next message, when available. |
| `/default` | Save the current choice or select a different default. |
| `/new` | Start a fresh conversation with the saved default. |
| `/history` | Restore a saved AI Hub conversation in this folder. |
| `/delete-chat` | Choose and delete a local AI Hub conversation. |
| `/restart-thread` | Start a new provider session within the current AI Hub conversation. |
| `/mode` | Choose native Default or Plan mode where supported. |
| `/usage` | Read the active account's remaining provider quota. |
| `/add-account` | See supported CLIs, sign in or link an existing profile. |
| `/accounts` | Review connected accounts or rename a Codex or Claude profile. |
| `/refresh` | Check for newly installed CLIs, changed logins and models. |
| `/attach`, `/detach` | Add or remove a file in the current draft. |
| `/paste-image` | Attach an image from the system clipboard. |
| `/diff` | Review staged and unstaged Git changes. |
| `/tools` | Inspect recent tool actions and output from the open chat. |
| `/doctor` | Check installed versions, sign-in status and model availability. |
| `/help`, `/quit` | Show the guide or close AI Hub. |

## Use several accounts

For each additional Claude or Codex account, use `/add-account`, choose the CLI, and select a sign-in method or an existing configuration folder. Give it a recognizable label. You can search for that label in the model picker. Each profile has a separate ID, so changing the label preserves its links to previous sessions.

AI Hub looks for `~/.codex`, `~/.claude`, folders such as `~/.codex-second` and `~/.claude-work`, and the configured `CODEX_HOME` and `CLAUDE_CONFIG_DIR` paths. Discovered profiles start with a folder label. When you open their model menu, AI Hub uses the email reported by the CLI if available. You can set your own label in `/accounts`.

Sign-in runs through the provider’s CLI. AI Hub sets the selected Codex or Claude configuration directory, excludes common authentication overrides for those profiles, and passes a limited set of shell variables to provider subprocesses. For a managed setup that needs additional variables, add their names to a profile’s `PassEnv` list in `settings.json`, or set `AI_HUB_PROVIDER_ENV` to a comma-separated list of names for the current AI Hub process. Keep values in your shell or credential manager. Labels are for display. An external login change, shared credential store or managed provider configuration can change the identity behind a profile. [Codex authentication](https://developers.openai.com/codex/auth) · [Claude environment variables](https://code.claude.com/docs/en/env-vars)

## Where the models come from

AI Hub has adapters for six CLIs. It ships no model catalog or reasoning presets. It asks each connected CLI for its choices. The CLI may contact its provider and some may create an empty session to report capabilities. A sign-in check cannot guarantee access to every model. If a CLI cannot report its available models, AI Hub shows that the list is unavailable.

| CLI | Model discovery |
| --- | --- |
| Codex | Uses [App Server](https://developers.openai.com/codex/app-server/) for models, interactive turns, and supported tool approvals. If unavailable, visible entries in that profile’s local model cache are marked **cached**. |
| Claude Code | Reads model options from the [Claude CLI](https://code.claude.com/docs/en/cli-reference) initialization response. |
| Antigravity | Checks `agy login --status` and reads model options from `agy acp`. |
| Cursor | Checks `cursor-agent` or `agent` status and reads its ACP options. |
| GitHub Copilot | Uses [Copilot ACP](https://docs.github.com/en/copilot/reference/copilot-cli-reference/acp-server) to check session availability. If ACP omits the catalog, AI Hub checks both Copilot SDK catalogs. If neither lists models, a connected account can still use Copilot Auto. |
| OpenCode | Checks its authentication list and uses ACP model choices. |

[Agent Client Protocol](https://agentclientprotocol.com/protocol/v1/session-config-options) options can change when the model changes. AI Hub checks options for the selected model when necessary. When the provider reports no reasoning levels, it uses the provider’s settings. Changing the active model leaves your saved default in place.

If you signed in to GitHub Copilot inside OpenCode, look for those models under the OpenCode profile. To use the standalone Copilot profile, authenticate the Copilot CLI through `/add-account` or `copilot login`, then run `/refresh`.

## History and local data

Opening AI Hub or typing `/new` starts an empty chat with your default model. To continue a saved chat with its previous model and reasoning level, choose it from `/history` in the same project.

AI Hub stores its own conversation and tracks each account’s session ID. Providers that support resuming can pick up their original thread. When a turn needs to replay earlier chat text, AI Hub offers a preview and asks whether to share it, send without it, or cancel. The recent excerpt is capped at 12,000 characters. Tool state and provider-specific context stay with their respective sessions. Chats started directly inside a provider’s interface remain in that provider’s history.

Settings, completed turns and profile labels are stored locally as JSON. Run `ai-hub --no-history` to skip writing local transcripts for that run, or use `/delete-chat` to remove an existing local transcript. Manage any retained provider copy through that provider. New profiles created through AI Hub may include credentials managed by the provider.

| System | Default AI Hub folder |
| --- | --- |
| macOS | `~/Library/Application Support/ai-hub` |
| Linux | `$XDG_CONFIG_HOME/ai-hub` or `~/.config/ai-hub` |
| Windows | `%AppData%\ai-hub` |

Set `AI_HUB_HOME` to use a different folder. External profiles stay where you linked them. AI Hub has no hosted account or telemetry service. Your agents still communicate with their providers.

- **An agent is missing.** Make sure its command works in the same terminal, then run `/refresh`.
- **A model is missing.** Try `/refresh`, then reopen the model menu. Check your CLI login and account access.
- **History looks empty.** Open AI Hub in the same folder where you started the chat. Check the selected account and the assistant’s own history settings.
- **An old session won’t resume.** Check that the same account is signed in and the original model is still available. If the provider deleted its session, start a new chat and copy the relevant details.

## Help review the preview

Try changing your default, quitting, and reopening an old chat from the same folder. Check the account and model shown at the prompt before sending your next message. If something goes wrong, share the steps, operating system, terminal and output of `ai-hub --version`. Remove account names, credentials and private project details from any screenshots or logs.

## Development

Run `go test ./...` and `go vet ./...` from this folder. The tests use simulated CLIs, so they don’t require subscriptions or spend model credits. See [the release checklist](PUBLISHING.md) for the separate live compatibility checks. The CI workflow targets macOS, Linux and Windows.

### Packaging for npm

From a source checkout with Node.js, npm and Go installed, run `npm test` to test the Go code and a global npm installation in a temporary directory. Run `npm pack` to build all six executables and create the archive in the current folder. The published package contains the launcher, executables, license, README and package metadata.

See `PUBLISHING.md` in the source checkout for instructions on publishing a release.
