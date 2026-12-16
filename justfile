# embedded-tracker tasks. Run `just` to list recipes.

prefix := env("PREFIX", home_directory() / ".local")
bin := prefix / "bin" / "et"
unit := "embedded-tracker"

export CGO_ENABLED := "0"

[private]
default:
    @just --list

# Build ./et
build:
    go build -o et ./cmd/et

# Run tests with the race detector (-race requires cgo)
test:
    CGO_ENABLED=1 go test -race ./...

# Check formatting (gofmt), then run go vet and staticcheck
lint:
    #!/usr/bin/env bash
    set -euo pipefail
    unformatted="$(git ls-files -z '*.go' | xargs -0 -r gofmt -l)"
    if [ -n "$unformatted" ]; then
        echo "gofmt needed (run 'just fmt'):" >&2
        echo "$unformatted" >&2
        exit 1
    fi
    go vet ./...
    go tool staticcheck ./...

# Format all Go code
fmt:
    gofmt -w cmd internal

# Run a dev server against a throwaway DB (extra args go to `et serve`)
[positional-arguments]
run *args: build
    ./et serve --db "${TMPDIR:-/tmp}/embedded-tracker-dev.db" "$@"

# Install the binary to $PREFIX/bin (default ~/.local/bin)
install: build
    mkdir -p "$(dirname "{{ bin }}")"
    install -m755 et "{{ bin }}"

# Remove the installed binary (keeps the database)
uninstall: service-uninstall
    rm -f "{{ bin }}"
    @echo "removed {{ bin }}"

# Everything: binary, service (systemd, or launchd on macOS), sandbox socket, agents' skills (args go to `et install`)
[positional-arguments]
setup *args: build
    ./et install --prefix "{{ prefix }}" "$@"

# Install and start the service (systemd user units, or a launchd agent on macOS)
[positional-arguments]
service-install *args: build
    ./et install service --prefix "{{ prefix }}" "$@"

# Stop and remove the service
service-uninstall:
    if [ -x "{{ bin }}" ]; then "{{ bin }}" uninstall service; fi

# Rebuild and update everything installed, keeping its settings (the socket stays up)
update: build
    ./et install

# Start the service (and its socket)
[linux]
start:
    systemctl --user start {{ unit }}.socket {{ unit }}

# Start the service
[macos]
start:
    "{{ bin }}" service start

# Stop the service and its socket
[linux]
stop:
    systemctl --user stop {{ unit }}.socket {{ unit }}

# Stop the service
[macos]
stop:
    "{{ bin }}" service stop

# Restart the service
restart:
    "{{ bin }}" service restart

# Show service status
status:
    "{{ bin }}" service status

# Follow service logs
logs:
    "{{ bin }}" service logs
