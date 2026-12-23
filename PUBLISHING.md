# Publishing AI Hub on npm

The executable is always called `ai-hub`. The package name in `package.json` controls what people type after `npm install -g`.

## Choose a name

The proposed name is `@ai-hub-cli/cli`. You need permission to publish packages under the npm user or organization named `ai-hub-cli`. If you already have an npm account, you can use your username as the scope instead. For example, the npm user `alex` could use `@alex/ai-hub`.

1. Run `npm login` and then `npm whoami` to check the active user.
2. Choose a scope you control. To change the name, run `npm pkg set name="@alex/ai-hub"` with your own username. If you prefer an unscoped name, check `npm view ai-hub-cli` first. Only the registry can confirm that you can claim a name.
3. Update the install example in the README to match the final name and remove the local preview wording before release.

## Test a local build

Run these commands from the source directory with Go and Node.js installed.

```sh
npm test
npm pack
```

The test installs the archive in a temporary global directory and checks the version and help output. To keep the CLI installed on your computer, run `npm install -g ./filename.tgz` using the filename printed by `npm pack`.

## Publish a public release

When ready to release version 0.1.0, use the following commands. The last command uploads the package to the public registry. Follow npm’s authentication prompts.

```sh
npm version 0.1.0 --no-git-tag-version
npm test
npm publish --access public --dry-run
npm publish --access public
```

Review the dry run before uploading. It should list the six native executables, launcher, package metadata, README and MIT license. For each later release, choose a new version number. The packaging script embeds that version in the Go binaries.

Verify the release from another directory, substituting your final package name if you changed it.

```sh
npm install -g @ai-hub-cli/cli
ai-hub --version
```

See npm’s guides to [scopes](https://docs.npmjs.com/cli/v11/using-npm/scope/) and [publishing a public scoped package](https://docs.npmjs.com/creating-and-publishing-scoped-public-packages/).
