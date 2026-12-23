# AI Hub

Start a chat with Codex, ask Claude for a second opinion, then switch back without opening another terminal. AI Hub gives the coding assistants already on your computer a shared chat window.

Imagine you used your work account to investigate a bug on Friday. Over the weekend you changed your default to a personal Claude account. On Monday, open the project, type `/history`, and pick Friday’s chat. You’ll see the conversation again, with the work account and model selected.

AI Hub is free and [MIT licensed](LICENSE). You still need access to the agents you use. Their subscriptions, usage limits and charges apply.

## Get started

You need at least one supported CLI on your PATH. It’s easiest to sign in to that CLI first. You can also sign in to Codex and Claude from AI Hub.

### Install AI Hub

The npm package is named `ai-hub-terminal`. Run it with `ai-hub`. The installer includes native executables for macOS, Windows and Linux on x64 and ARM64. You need [Node.js](https://nodejs.org/) 18 or newer.

**Preview download** — [Download AI Hub 0.1.0-dev](https://raw.githubusercontent.com/isalim079/ai-hub/main/releases/ai-hub-terminal-0.1.0-dev.tgz) · [SHA-256 checksum](https://github.com/isalim079/ai-hub/blob/main/releases/SHA256SUMS)

Open a terminal in the download folder. Choose one of the following commands to install the preview globally.

```sh
npm install -g ./ai-hub-terminal-0.1.0-dev.tgz
```

With Yarn Classic, use `yarn global add file:./ai-hub-terminal-0.1.0-dev.tgz`. With modern Yarn, run `yarn dlx -p "ai-hub-terminal@file:/absolute/path/ai-hub-terminal-0.1.0-dev.tgz" ai-hub` from your project directory, using the absolute path to your download.

**Registry installation** — Once this project’s first npm release is published, you can install it by name.

```sh
npm i -g ai-hub-terminal
ai-hub --version
```

### Build from source

Install [Go 1.23 or newer](https://go.dev/dl/). Open a terminal in the folder containing this README and run the following command.

```sh
go install .
```

Go puts the executable in your Go bin directory, usually `~/go/bin` on macOS and Linux or `%USERPROFILE%\go\bin` on Windows. Add that directory to your PATH if your terminal can’t find `ai-hub`. AI Hub uses only the Go standard library.

**From a binary** — If you have a build for your operating system and CPU, put `ai-hub` (or `ai-hub.exe`) in a directory on your PATH. You can skip the Go installation.

Now open a project you trust and run:

```sh
ai-hub
```

The first time, choose an agent, an account if prompted, and a model. That choice becomes your default. On later launches, AI Hub opens a fresh chat with that default. It checks which commands are installed and waits until you need an agent before starting it.

Use **↑** and **↓** to move, type to filter the list, press **Enter** to choose, or press **Esc** to go back. If your terminal doesn’t support interactive menus, enter the number beside an option.

## Everyday commands

| Type | What happens |
| --- | --- |
| `/model` | Switch the agent, account or model for this chat. |
| `/codex`, `/claude`, `/agy`, `/cursor`, `/copilot`, `/opencode` | Jump straight to an agent’s menu. |
| `/default` | Make the current selection your default or pick another one. |
| `/new` | Start a fresh conversation with your default. |
| `/history` | Find a saved chat from this folder, newest first. |
| `/accounts` | Add, link, sign in to or rename a Codex or Claude profile. |
| `/refresh` | Check for newly installed CLIs and clear cached model lists. |
| `/help` | Show a quick guide. |
| `/quit` | Close AI Hub. Completed conversations are already saved. |

Changing the default leaves an ongoing chat alone. If the current chat is still empty, the new default takes effect immediately. Press **Ctrl+C** while waiting to cancel a reply. To send a message that starts with a slash, type it twice, as in `//example`.

## Use several accounts

If you have three Claude accounts, open `/accounts` and choose **Add Claude** for each additional account. Choose **Sign in to a new profile** or **Link an existing configuration directory**. Give each one a recognizable email or user ID. The same steps work for Codex.

Your `/claude` menu could look like this:

```text
  Claude (alex@example.com)
› Claude (alex@work.example)
  Claude (client-42)
  + Add account
```

There’s no fixed account limit. Each profile has its own ID and configuration directory. Renaming a label keeps your chat links intact. If you’re switching to a different person’s login, add a new profile so older chats stay associated with the original one.

AI Hub looks for `~/.codex`, `~/.claude`, folders such as `~/.codex-second` and `~/.claude-work`, and the configured `CODEX_HOME` and `CLAUDE_CONFIG_DIR` paths. Discovered profiles start with a folder label. When you open their model menu, AI Hub uses the email reported by the CLI if available. You can set your own label in `/accounts`.

Sign-in runs through the provider’s CLI. AI Hub sets [CODEX_HOME](https://developers.openai.com/codex/auth) or [CLAUDE_CONFIG_DIR](https://code.claude.com/docs/en/env-vars) for the selected process and clears common API key overrides for that CLI. Your shell’s environment stays unchanged. Labels are for display. An external login change, shared credential store or managed provider configuration can change the identity behind a profile.

## What happens when you switch?

AI Hub saves each completed exchange in the current project’s history. A chat remembers its selected account and model string, plus native session IDs where available. The next message resumes the agent’s own session when supported. If the agent doesn’t support resuming, AI Hub provides recent conversation text in a fresh session.

When you switch to a different agent or account, AI Hub asks before sending conversation text with your next message. Choose **N** to send nothing. To start separately, use `/new` and then `/model` before typing your request.

A handoff can include up to 12,000 characters of recent questions and replies. It can miss earlier details. Files on disk stay in the same project. An agent’s private state, individual tool outputs and approvals don’t transfer. Reopening a chat doesn’t roll back changes to your files.

## Agent support

This is an early build. CLI versions and account permissions affect which models and actions are available.

| Agent | How AI Hub connects |
| --- | --- |
| Codex | [App Server](https://developers.openai.com/codex/app-server/) for models and account details, then `codex exec` for messages. |
| Claude Code | [Claude CLI](https://code.claude.com/docs/en/cli-reference) in print mode. Choose a model alias or enter a full model ID. |
| Antigravity | `agy acp` |
| Cursor | `cursor-agent acp` or `agent acp` |
| GitHub Copilot | [copilot --acp](https://docs.github.com/en/copilot/reference/copilot-cli-reference/acp-server) |
| OpenCode | `opencode acp` |

The last four use the [Agent Client Protocol](https://agentclientprotocol.com/) and their CLI’s current login. AI Hub reads the model choices the agent reports. You can also enter an ID manually. A provider can change what an alias like `sonnet` points to. Use a versioned model ID when a specific version matters.

ACP replies stream as they arrive. Codex and Claude replies appear when the CLI finishes. AI Hub declines interactive ACP permission requests in this build. Actions already allowed by an agent’s configuration can still run. Use trusted project folders.

## Local data and troubleshooting

Settings and chat text are stored locally in plain JSON. Treat these files as private. New profiles created through AI Hub also live under this directory and may contain provider-managed credentials.

| System | Default AI Hub folder |
| --- | --- |
| macOS | `~/Library/Application Support/ai-hub` |
| Linux | `$XDG_CONFIG_HOME/ai-hub` or `~/.config/ai-hub` |
| Windows | `%AppData%\ai-hub` |

Set `AI_HUB_HOME` to use a different folder. External profiles stay where you linked them. AI Hub has no hosted account or telemetry service. Your agents still communicate with their providers.

- **An agent is missing.** Make sure its command works in the same terminal, then run `/refresh`.
- **A model is missing.** Try `/refresh`, then reopen the model menu. Check your CLI login and account access.
- **History looks empty.** Open AI Hub in the same folder where you started the chat. History is grouped by the project’s full path and only includes AI Hub conversations.
- **An old session won’t resume.** Check that the same account is signed in and the original model is still available. You can still read the saved transcript. If the provider deleted its session, start a new chat and copy the relevant details.

## Help review the preview

Try changing your default, quitting, and reopening an old chat from the same folder. Check the account and model shown at the prompt before sending your next message. If something goes wrong, share the steps, operating system, terminal and output of `ai-hub --version`. Remove account names, credentials and private project details from any screenshots or logs.

## Development

Run `go test ./...` and `go vet ./...` from this folder. The tests use simulated CLIs, so they don’t require subscriptions or spend model credits. The CI workflow targets macOS, Linux and Windows.

### Packaging for npm

From a source checkout with Node.js, npm and Go installed, run `npm test` to test the Go code and a global npm installation in a temporary directory. Run `npm pack` to build all six executables and create the archive in the current folder. The published package contains the launcher, executables, license, README and package metadata.

See `PUBLISHING.md` in the source checkout for instructions on publishing a release.
