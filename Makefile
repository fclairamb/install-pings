.PHONY: build test lint run db db-stop

build:
	CGO_ENABLED=0 go build -trimpath -o install-pings .

# The tests need a PostgreSQL: `make db`, then export the URL it prints.
test:
	go test -race ./...

lint:
	golangci-lint run ./...

run:
	go run .

# A throwaway PostgreSQL on a free local port. No password: it listens on
# 127.0.0.1 only and holds nothing.
db:
	@docker run -d --rm --name install-pings-test-db -e POSTGRES_HOST_AUTH_METHOD=trust \
		-p 127.0.0.1::5432 postgres:18-alpine >/dev/null
	@until docker exec install-pings-test-db psql -U postgres -h 127.0.0.1 -c 'select 1' >/dev/null 2>&1; do sleep 0.5; done
	@echo "export PINGS_TEST_DATABASE_URL='postgres://postgres@$$(docker port install-pings-test-db 5432/tcp)/postgres?sslmode=disable'"

db-stop:
	docker stop install-pings-test-db
