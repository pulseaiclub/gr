GO ?= go

.PHONY: all test race stress bench clean
all: test

test:
	$(GO) test ./...
	CGO_ENABLED=0 $(GO) test ./...

race:
	$(GO) test -race ./...

stress:
	$(GO) test -run 'TestCancelDuringInitialization|TestExitAndCancellation|TestExplicitAbort' -count=20 .
	$(GO) test -run 'TestBuiltinPipeline|TestPersistentStateAndCommandEnv|TestClose' -count=20 .

bench:
	$(GO) test -run '^$' -bench . -benchmem -benchtime=1s -count=3 .

clean:
	$(GO) clean
