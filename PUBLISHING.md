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

## Publish the tested preview

The preview archive in `releases` contains the launcher, six native executables, package metadata, license and README. Verify its checksum against `releases/SHA256SUMS` before publishing. These commands intentionally put the preview on the `latest` tag for installation by name.

```sh
npm publish ./releases/ai-hub-terminal-0.1.0-dev.tgz --access public --tag latest --dry-run
npm publish ./releases/ai-hub-terminal-0.1.0-dev.tgz --access public --tag latest
```

Complete npm’s authentication prompt. Keep tokens, recovery codes and one-time passwords private.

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

Use a new version for every release. With Node.js, npm and Go installed, change the version in `package.json`, run `npm test`, then run `npm pack --pack-destination releases`. Update the checksum and release links. Review the new archive before publishing it. The build embeds the npm version in all six executables.
