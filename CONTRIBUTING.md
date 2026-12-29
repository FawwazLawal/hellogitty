# Contributing to HelloGitty

## Prerequisites

- **Go 1.26.9+** (see `go.mod`)
- **Git**
- A GitHub personal access token (or `gh auth login`)

## Getting started

```bash
git clone https://github.com/FawwazLawal/hellogitty.git
cd hellogitty

# Create your config — list the repos you want to monitor
cp hellogitty.example.json hellogitty.json
# Edit hellogitty.json: add your repos, adjust interval if needed

# Build and run
go build -o hellogitty ./cmd/hellogitty
./start.sh
```

`start.sh` handles the GitHub token, builds from source, starts the server, and opens the dashboard at `localhost:7340`.

## Development workflow

1. Branch from `dev`:
   ```bash
   git checkout dev && git pull
   git checkout -b your-branch-name
   ```
2. Make your changes.
3. Run tests and vet:
   ```bash
   go test ./...
   go vet ./...
   ```
4. Open a pull request targeting **`dev`**. Keep PRs focused — one issue or feature per PR.

### Changing the web app

The screens live in `frontend/`. You need pnpm and Node at the versions in `frontend/package.json` and `.nvmrc`; npm and yarn won't work.

The Go binary embeds the built files in `web/app`. Don't commit them with your change: they are generated, so two pull requests that both carry them always conflict. To see your change in the app, run `scripts/bundle.sh build` and then `go build`. Before you commit, put the old files back:

```bash
git checkout -- web/app && git clean -fd web/app
```

Once a group of screen changes has merged, one pull request rebuilds `web/app` with `scripts/bundle.sh build` and changes nothing else.

The browser tests run on every pull request. To run them yourself, with made-up data and no token:

```bash
cd frontend && pnpm exec playwright install chromium && cd ..
scripts/bundle.sh build
scripts/browser-tests.sh
```

A test that fails for a known fault, or may be skipped, is listed in `frontend/e2e/ci-summary.mjs`. When you fix such a fault, delete its line.

The `main` branch is for releases only. All work targets `dev`.

## Code style

- **Go**: standard formatting (`gofmt`). Run it before committing.
- **Web templates**: `html/template` in the `web/` directory.
- **CSS**: custom properties for theming — define colors and spacing as variables, not hard-coded values.

## What NOT to submit

- `local/`, `notes/`, or anything in `.gitignore`
- Generated files (`*.db`, `*.log`, `snapshot.json`)
- Secrets, tokens, or your personal `hellogitty.json`

## Reporting issues

Open an issue on the GitHub repository. Include what you expected, what happened, and steps to reproduce.

## License

This project is licensed under the Business Source License 1.1. See [LICENSE](LICENSE) for details.
