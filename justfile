# Common dev commands. Run `just` to list them.
# `just` is pinned in mise.toml.

set shell := ["bash", "-euo", "pipefail", "-c"]

image := "urbanist-timetable"

[private]
default:
    @just --list --unsorted

# run against ./config.toml with text logs
[group('dev')]
run config="config.toml":
    go run ./cmd/urbanist-timetable --config {{config}} --log-format=text clock run

# fetch once and print each board without pushing
[group('dev')]
preview config="config.toml":
    go run ./cmd/urbanist-timetable --config {{config}} --log-format=text clock preview

# show departures in a browser at http://127.0.0.1:8080
[group('dev')]
serve config="config.toml":
    TIMETABLE_CONFIG={{config}} go run ./cmd/urbanist-timetable --log-format=text serve

# run the site with accounts at http://localhost:8080, its database in tmp/; then just host-invite NAME
[group('dev')]
host systems="mta-subway,mbta,bart,cta":
    TIMETABLE_PUBLIC_URL=http://localhost:8080 TIMETABLE_DATABASE=tmp/accounts.db TIMETABLE_SYSTEMS={{systems}} \
        go run ./cmd/urbanist-timetable --log-format=text host

# make an account on the site of just host, and print its link
[group('dev')]
host-invite name:
    TIMETABLE_PUBLIC_URL=http://localhost:8080 TIMETABLE_DATABASE=tmp/accounts.db go run ./cmd/urbanist-timetable host invite "{{name}}"

# build the binary to bin/urbanist-timetable
[group('dev')]
build:
    mkdir -p bin && go build -o bin/urbanist-timetable ./cmd/urbanist-timetable

# go test with the race detector, no cache (matches CI)
[group('verify')]
test:
    go test -race -count=1 ./...

# golangci-lint (also checks formatting)
[group('verify')]
lint:
    golangci-lint run

# apply gofumpt + goimports
[group('verify')]
fmt:
    golangci-lint fmt

# regenerate render golden files after an intended layout change
[group('verify')]
golden:
    go test ./internal/render -update

# check every catalog system against its live feeds
[group('verify')]
catalog-check:
    go test -count=1 -v ./pkg/transit/catalog -run TestLive -live -timeout 10m

# build the example importer, a module of its own, from public packages only
[group('verify')]
example:
    cd examples/departures && go vet ./... && go build -o /dev/null .

# validate the GoReleaser config and build a snapshot for this machine
[group('verify')]
release-check:
    goreleaser check
    goreleaser build --snapshot --clean --single-target

# lint, tests, the example importer and the example config; CI also runs release-check, the oldest Go and a Docker build
[group('verify')]
ci: lint test example
    go run ./cmd/urbanist-timetable --config config.example.toml config validate

# build the Docker image
[group('docker')]
docker-build:
    docker build -t {{image}} .

# run the Docker image against ./config.toml, passing through its secrets
[group('docker')]
docker-run config="config.toml":
    @# Docker creates a directory at a missing bind-mount source.
    @test -f {{config}} || { echo "{{config}} not found: cp config.example.toml {{config}}" >&2; exit 1; }
    docker run --rm -v "$(realpath {{config}}):/config/config.toml:ro" \
        -e AWTRIX_PASSWORD -e TRANSITLAND_API_KEY -e METRO_LISBOA_CLIENT_ID -e METRO_LISBOA_CLIENT_SECRET \
        {{image}}

# run the web app in the Docker image at http://127.0.0.1:8080, against ./config.toml
[group('docker')]
docker-serve config="config.toml":
    @test -f {{config}} || { echo "{{config}} not found: cp config.example.toml {{config}}" >&2; exit 1; }
    docker run --rm -p 127.0.0.1:8080:8080 -v "$(dirname "$(realpath {{config}})"):/config:ro" \
        -e TIMETABLE_CONFIG="/config/$(basename "$(realpath {{config}})")" -e TIMETABLE_LISTEN=0.0.0.0:8080 -e TIMETABLE_WEB_PASSWORD -e TIMETABLE_PUBLIC_URL \
        -e AWTRIX_PASSWORD -e TRANSITLAND_API_KEY -e METRO_LISBOA_CLIENT_ID -e METRO_LISBOA_CLIENT_SECRET \
        -e CTA_API_KEY -e TFL_APP_KEY \
        {{image}} serve

# start compose.yaml with the local image on port 8080, open to your network; run docker-build first
[group('docker')]
compose-up:
    TIMETABLE_IMAGE={{image}} docker compose up -d

# stop what compose-up started, and keep its boards
[group('docker')]
compose-down:
    TIMETABLE_IMAGE={{image}} docker compose down

# check that compose.yaml works with the local image: it starts, saves a change and keeps it
[group('docker')]
compose-check:
    #!/usr/bin/env bash
    set -euo pipefail
    export TIMETABLE_IMAGE={{image}} TIMETABLE_PORT=127.0.0.1:18080 COMPOSE_PROJECT_NAME=urbanist-timetable-check
    api=http://127.0.0.1:18080/api/v1
    trap 'code=$?; [ $code = 0 ] || docker compose logs; docker compose down --volumes --timeout 5; exit $code' EXIT
    docker compose up --detach --wait --wait-timeout 60
    version=$(curl -fsS -D - -o /dev/null $api/config | tr -d '\r' | sed -n 's/^[Ee][Tt][Aa][Gg]: //p')
    curl -fsS -X PATCH $api/settings -H "If-Match: $version" -H 'Content-Type: application/json' \
        -d '{"values": {"clock.quiet_hours": "23:30-06:30"}}'
    # Another container, with the same volumes.
    docker compose up --detach --wait --wait-timeout 60 --force-recreate
    curl -fsS $api/config | grep -q '"clock.quiet_hours":"23:30-06:30"'
    echo "compose.yaml works"
