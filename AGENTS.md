# Lastab

Go desktop app (MyGo native UI, `internal/ui`, `internal/shell`, `internal/theme`) plus the `lastab` CLI (`cmd/lastab`); both share one SQLite database through the MyGo-free business packages in `internal/`.

- Check: `go vet ./... && go test ./...`. CI also runs gofmt, staticcheck, golangci-lint, `go tool mygo i18n check` and `go run ./scripts/autospace -check`.
- After editing `design/tokens.json` or `locales/*.json`: `go run ./scripts/gentokens`, `go tool mygo generate`, `go run ./scripts/autospace`.
- Secrets are masked (`internal/redact`) in everything shown outside the editor and in CLI output; never weaken that.
- Upgrade MyGo (0.x, pinned in go.mod) only in its own commit.
