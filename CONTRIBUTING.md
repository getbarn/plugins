# Contributing to Barn's Plugins

Thanks for helping. The full flow, for features, bug fixes, contributions and releases across this repository and [getbarn/barn](https://github.com/getbarn/barn), is in Barn's [docs/development-flow.md](https://github.com/getbarn/barn/blob/main/docs/development-flow.md). The short version:

1. **Start with an issue**, unless the change is small and obvious. Pull requests aren't a feature-request channel: agree the approach in an issue first. A new first-party Plugin always starts with an issue.
2. **Fork, and branch from `main`.**
3. **Test it against Barn's `main`.** Build `barn` from [getbarn/barn](https://github.com/getbarn/barn) (`go build -o barn ./cmd/barn`), then:
   ```sh
   go run ./cmd/plugins build
   BARN=/path/to/barn go run ./cmd/plugins test         # barn plugin test, for every Plugin
   barn plugin test --update plugins/<name>             # accept new output; review the golden files' diff
   BARN=/path/to/barn BARN_SRC=/path/to/barn go test -tags e2e ./e2e
   gofmt -w <your files>
   ```
   Add or update the Plugin's `barn plugin test` cases under `plugins/<name>/testdata/`. A bug fix starts with a case that fails without it.
4. **Follow the conventions:** commit messages like `fix: <what is now true, as a sentence>` (`feat`, `fix`, `docs`, `test`, `refactor`, `chore`, `ci`), and the words Barn's [GLOSSARY.md](https://github.com/getbarn/barn/blob/main/GLOSSARY.md) defines.
5. **Leave releases to the maintainer:** don't bump a Plugin's `version`, and don't touch `keys/` or `.github/` unless the issue asks for it.
6. **Open the pull request** against `main`, with `Fixes #N` and how you tested it. The maintainer approves the first CI run from a fork and reviews every change.

**Your own Plugin doesn't need to be here.** This repository holds only the first-party Plugins listed in the Catalog. Publish yours in your own repository, under any license, and users add it with `barn plugin add github.com/<owner>/<repo>`. See the [authoring guide](docs/authoring.md).

**Security issues:** don't open a public issue. Contact the maintainer privately.

By contributing, you agree that your contribution is licensed under the [Apache License 2.0](LICENSE).
