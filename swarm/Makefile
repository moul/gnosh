GO ?= go
LISTEN ?= 127.0.0.1:7341
DATA ?= .run/data

.PHONY: test check build run run-split demo browser-check

# Unit, acceptance and integration tests with the race detector.
test:
	$(GO) vet ./...
	$(GO) test -race ./...

check: test
	test -z "$$(gofmt -l .)"

build:
	mkdir -p bin
	$(GO) build -o bin/ ./cmd/...

# swarmd plus the console in one process on localhost, with the built-in
# simulator driver. State lives in $(DATA).
run:
	mkdir -p $(dir $(DATA))
	$(GO) run ./cmd/swarm-console -listen $(LISTEN) -data $(DATA)

# The same with separate swarmd and console processes.
run-split: build
	mkdir -p -m 700 $(DATA)
	bin/swarmd -state $(DATA) -driver $(CURDIR)/bin/swarmsim -engine-id sim-v1 & \
	  pid=$$!; trap 'kill $$pid' EXIT INT TERM; \
	  sleep 1; bin/swarm-console -listen $(LISTEN) -daemon-socket $(DATA)/swarm.sock

# Restart and 50-todo scenarios of swarmd with the simulator.
demo:
	$(GO) test -count=1 -v ./acceptance -run '^Test(Restart|Prototype50)$$'

# Chromium check of the console (needs Node 20 and Playwright).
browser-check:
	mkdir -p console/.work
	$(GO) build -o console/.work/ ./cmd/swarm-console ./cmd/swarmd ./cmd/swarmsim
	console/.work/swarm-console -export console/.work/demo.html
	cd console && node browser.cjs
