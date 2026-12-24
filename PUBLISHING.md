# Publishing AI Hub

`ai-hub-terminal` is an unscoped public npm package. Its terminal command is `ai-hub`. A personal npm account can publish it if the name is available or the account is already a maintainer. You don’t need an organization.

## Before publishing

Enable [two-factor authentication](https://docs.npmjs.com/configuring-two-factor-authentication/) on your npm account. From the project folder, sign in and check the registry.

```sh
npm login --auth-type=web
npm whoami
npm view ai-hub-terminal maintainers repository.url
```

For the first release, a 404 means the registry has no public entry for this exact name. npm can still [reject a name that is too similar to an existing package](https://docs.npmjs.com/package-name-guidelines/), even if a dry run passed. If a different project owns the name, stop and choose another one. If the registry is unreachable, retry from a connected terminal.

## Build and publish the release

Run the tests before packing. The archive contains the launcher, six native executables, package metadata, license and README. Publish the same archive you reviewed in the dry run.

```sh
npm test
mkdir -p releases
npm pack --pack-destination releases
npm publish ./releases/ai-hub-terminal-0.3.0.tgz --access public --tag next --dry-run
npm publish ./releases/ai-hub-terminal-0.3.0.tgz --access public --tag next
```

Complete npm’s authentication prompt. Keep tokens, recovery codes and one-time passwords private.

## Release checks

Before promoting `0.3.0`, record the tested CLI versions and pass the following checks in a disposable Git project.

| Provider | Live check |
| --- | --- |
| Codex | Attach a PNG, check `/usage`, answer a planning question in `/mode`, then explicitly switch to Default and approve a file action. Verify `/diff`. |
| Copilot | Verify account model discovery or select Auto. Approve one tool request and decline another. Confirm both turns end clearly. |
| Antigravity | Switch from another provider without sharing history, enter native Plan mode, and compare `/usage` to `agy usage`. Repeat the handoff with consent to verify follow-up context. |
| Claude, Cursor and OpenCode | Run a discovery and reply smoke test when signed-in accounts are available. Record skipped checks explicitly. |

Verify that a fresh launch is blank, `/history` restores the saved chat, and Ctrl+C during a reply keeps the terminal usable. Run clean npm installation checks on macOS, Windows, and Linux and a Yarn installation check. Keep accounts and tokens out of test fixtures. A test double can exercise quota exhaustion without using a real account's quota.

On VS Code's terminal, tmux, and Windows Terminal, check clipboard image attachment or its file fallback, scrolling during a reply, and restoring the terminal after `/quit`. Have five first-time users try attaching a screenshot, planning a change, checking quota, switching accounts without sharing history, and restoring the chat. Aim for four of five to finish all tasks without help.

Publish under `next` and install that tag to verify the exact registry artifact. Once the checks pass, promote the same version with `npm dist-tag add ai-hub-terminal@0.3.0 latest`.

## Verify the public package

Run [Verify public npm install](https://github.com/isalim079/ai-hub-terminal/actions/workflows/npm-install.yml) after npm finishes processing each release. It checks the public `latest` tag and installs by name in clean environments on macOS, Linux and Windows. The same shell must resolve `ai-hub --version` immediately after installation.

If npm shows `0.0.0-stage`, it is serving a placeholder with no command. Check `npm stage list ai-hub-terminal` as the publisher. If your intended release is awaiting approval, review its version, publisher and checksum in [Staged Packages](https://docs.npmjs.com/staged-publishing/) before approving it with 2FA. If processing is still underway, wait for it to finish. Users who installed the placeholder need to run the global install again after the real release becomes available.

To check manually, run the following commands.

```sh
npm view ai-hub-terminal@latest version repository.url
npm i -g ai-hub-terminal
ai-hub --version
```

## Later releases

Use a new version for every release. With Node.js, npm and Go installed, update the version in `package.json` and `main.go`, run `npm test`, then run `npm pack --pack-destination releases`. Use the new archive filename in the publish command. The build embeds the npm version in all six executables.
