SWEEP ?= cloud
SWEEP_TIMEOUT ?= 360m
TESTACC_PARALLEL ?= 32

default: fmt lint install generate

.PHONY: build
build:
	go build -v ./...

.PHONY: install
install: build
	go install -v ./...

.PHONY: lint
lint:
	golangci-lint run

.PHONY: generate
generate:
	go generate ./internal/apiclient
	go generate ./internal/sentrydata
	go generate ./internal/providergen
	go generate ./

.PHONY: fmt
fmt:
	gofmt -s -w -e .

.PHONY: test
test:
	go tool gotestsum -- ./... -cover -timeout=120s -parallel=10 $(TESTARGS)

.PHONY: testacc
testacc:
	TF_ACC=1 go tool gotestsum -- ./... -cover -timeout 120m -p 2 -parallel=$(TESTACC_PARALLEL) $(TESTARGS)

.PHONY: sweep
sweep:
	# make sweep SWEEPARGS=-sweep-run=sentry_team
	# set SWEEPARGS=-sweep-allow-failures to continue after first failure
	@echo "WARNING: This will destroy infrastructure. Use only in development accounts."
	go tool gotestsum --format standard-verbose -- ./internal/provider -sweep=$(SWEEP) $(SWEEPARGS) -timeout $(SWEEP_TIMEOUT)
