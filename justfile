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

# golangci-lint (also checks formatting), and actionlint for the workflows
[group('verify')]
lint:
    golangci-lint run
    actionlint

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

# known vulnerabilities that the code can reach, in Go and the modules; asks vuln.go.dev
[group('verify')]
vuln:
    go run golang.org/x/vuln/cmd/govulncheck@latest ./...

# lint, tests, the example importer and the example config; CI also runs release-check, the oldest Go, a Docker build, compose-check and host-check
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
        -e CTA_API_KEY -e MTA_BUSTIME_KEY -e TFL_APP_KEY \
        {{image}}

# run the web app in the Docker image at http://127.0.0.1:8080, against ./config.toml
[group('docker')]
docker-serve config="config.toml":
    @test -f {{config}} || { echo "{{config}} not found: cp config.example.toml {{config}}" >&2; exit 1; }
    docker run --rm -p 127.0.0.1:8080:8080 -v "$(dirname "$(realpath {{config}})"):/config:ro" \
        -e TIMETABLE_CONFIG="/config/$(basename "$(realpath {{config}})")" -e TIMETABLE_LISTEN=0.0.0.0:8080 -e TIMETABLE_WEB_PASSWORD -e TIMETABLE_PUBLIC_URL \
        -e AWTRIX_PASSWORD -e TRANSITLAND_API_KEY -e METRO_LISBOA_CLIENT_ID -e METRO_LISBOA_CLIENT_SECRET \
        -e CTA_API_KEY -e MTA_BUSTIME_KEY -e TFL_APP_KEY \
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

# check the site with the local image and the settings of fly.toml: joining, keeping boards, and putting a backup back
[group('docker')]
host-check:
    #!/usr/bin/env bash
    set -euo pipefail
    name=urbanist-timetable-host-check
    dir=$(mktemp -d)
    trap 'code=$?; [ $code = 0 ] || docker logs $name; docker rm -f $name >/dev/null 2>&1; docker volume rm -f $name >/dev/null; rm -rf "$dir"; exit $code' EXIT
    sed -n "s/^\([A-Z_]*\) *= *'\(.*\)'$/\1=\2/p" fly.toml > "$dir/env"
    test -s "$dir/env"
    url=$(sed -n 's/^TIMETABLE_PUBLIC_URL=//p' "$dir/env")
    at=http://127.0.0.1:18081
    start() {
        # BART's address leads nowhere, so that this asks no agency for anything.
        docker run --detach --name $name --env-file "$dir/env" -e TIMETABLE_SYSTEMS=bart --add-host www.bart.gov:127.0.0.1 \
            --volume $name:/data --publish 127.0.0.1:18081:8080 {{image}} host >/dev/null
        curl -fsS --retry 30 --retry-delay 1 --retry-all-errors -o /dev/null $at/healthz 2>/dev/null
    }
    # As `fly ssh console` runs a command.
    as_root() { docker exec --user root $name "$@"; }
    api() { curl -fsS -H "Host: ${url#https://}" -H 'Content-Type: application/json' "$@"; }
    saved() { api -H "Cookie: $cookie" $at/api/v1/config | grep -q '"long_waits":"minutes"'; }
    refused() { [ "$(curl -s -o /dev/null -w '%{http_code}' -H "Host: ${url#https://}" -H "Cookie: $cookie" $at/api/v1/config)" = 401 ]; }

    docker volume create $name >/dev/null
    start
    link=$(as_root urbanist-timetable host invite Sam)
    [[ $link == "$url/join#"* ]]
    cookie=$(api -D - -o /dev/null -d "{\"link\": \"${link#*#}\"}" $at/api/v1/session | tr -d '\r' | sed -n 's/^[Ss]et-[Cc]ookie: \([^;]*\).*/\1/p')
    version=$(api -H "Cookie: $cookie" -D - -o /dev/null $at/api/v1/config | tr -d '\r' | sed -n 's/^[Ee][Tt][Aa][Gg]: //p')
    api -H "Cookie: $cookie" -H "If-Match: $version" -X PATCH -d '{"values": {"long_waits": "minutes"}}' $at/api/v1/settings >/dev/null
    saved
    # Another container, with the same volume.
    docker rm -f $name >/dev/null
    start
    saved

    # As `just site-sql` reads the database, which must not stop the site from saving.
    [ "$(docker exec --user app $name sqlite3 -readonly /data/accounts.db 'SELECT name FROM accounts')" = Sam ]
    for waits in time minutes; do
        version=$(api -H "Cookie: $cookie" -D - -o /dev/null $at/api/v1/config | tr -d '\r' | sed -n 's/^[Ee][Tt][Aa][Gg]: //p')
        api -H "Cookie: $cookie" -H "If-Match: $version" -X PATCH -d "{\"values\": {\"long_waits\": \"$waits\"}}" $at/api/v1/settings >/dev/null
    done

    as_root urbanist-timetable host backup /tmp/backup.db
    as_root urbanist-timetable host delete Sam --yes
    refused
    # As docs/hosting.md says to.
    as_root sh -euc 'cp /tmp/backup.db /data/restored.db; chown app:app /data/restored.db; rm -f /data/accounts.db-wal /data/accounts.db-shm; mv /data/restored.db /data/accounts.db'
    docker restart $name >/dev/null
    curl -fsS --retry 30 --retry-delay 1 --retry-all-errors -o /dev/null $at/healthz 2>/dev/null
    saved
    as_root urbanist-timetable host sign-out Sam
    refused
    echo "the host works"

# the live site's machine and its checks, and what /healthz answers
[group('site')]
site-status:
    fly status
    curl -sS -w ' (%{http_code})\n' "$(sed -n "s/^TIMETABLE_PUBLIC_URL *= *'\(.*\)'$/\1/p" fly.toml)/healthz"

# follow the live site's log
[group('site')]
site-logs:
    fly logs

# a shell on the live site's machine, as root; `urbanist-timetable host` has the site's own commands
[group('site')]
site-console:
    fly ssh console

# the live site's database in a SQL shell, or one query, such as "SELECT name FROM accounts"; read-only
[group('site')]
site-sql query="":
    @# As root, files that SQLite makes beside the database could stop the site from saving.
    fly ssh console --pty --user app -C {{quote('sqlite3 -readonly -box /data/accounts.db' + if query == "" { "" } else { ' "' + query + '"' })}}

# who has an account on the live site
[group('site')]
site-accounts:
    fly ssh console -C "urbanist-timetable host accounts"

# make an account on the live site and print its link; with --again, another link for someone who has one
[group('site')]
site-invite name *flags:
    fly ssh console -C {{quote('urbanist-timetable host invite "' + name + '" ' + flags)}}

# sign out all of someone's devices on the live site
[group('site')]
site-sign-out name:
    fly ssh console -C {{quote('urbanist-timetable host sign-out "' + name + '"')}}

# delete someone's account on the live site, and its boards
[group('site')]
[confirm("Delete this account and its boards from the live site? [y/N]")]
site-delete name:
    fly ssh console -C {{quote('urbanist-timetable host delete "' + name + '" --yes')}}

# back up the live site's accounts to R2 now
[group('site')]
site-backup:
    gh workflow run backup.yml --ref main

# deploy main to the live site now, for a fix that cannot wait for a release
[group('site')]
[confirm("Deploy main to the live site? [y/N]")]
site-deploy:
    gh workflow run publish.yml --ref main

# put an earlier image on the live site, such as 0.15.0 or sha-34b9a9e; `fly releases --image` lists them
[group('site')]
[confirm("Replace what the live site runs? [y/N]")]
site-rollback tag:
    fly deploy --image ghcr.io/mjrossi/urbanist-timetable:{{tag}} --ha=false

# tag main as a version, such as 0.15.0, and push the tag: that publishes it and deploys the live site
[group('release')]
[confirm("Publish this version, and deploy it to the live site? It cannot be taken back. [y/N]")]
release version:
    #!/usr/bin/env bash
    set -euo pipefail
    no() { echo "not released: $1" >&2; exit 1; }
    [[ "{{version}}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || no "{{version}} is not a version such as 1.2.3"
    git fetch --quiet --tags origin
    [ "$(git branch --show-current)" = main ] || no "switch to main first"
    [ -z "$(git status --porcelain)" ] || no "there are changes that are not committed"
    [ "$(git rev-parse HEAD)" = "$(git rev-parse origin/main)" ] || no "main is not the same as on GitHub"
    ! git rev-parse --quiet --verify "refs/tags/v{{version}}" >/dev/null || no "v{{version}} exists"
    grep -qF 'var version = "{{version}}"' cmd/urbanist-timetable/main.go || no "main.go has another version"
    grep -qF '## [{{version}}]' CHANGELOG.md || no "CHANGELOG.md has no section for {{version}}"
    git tag "v{{version}}"
    git push origin "v{{version}}"
