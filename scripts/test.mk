ifeq ($(shell getconf LONG_BIT),64)
  RACE=-race
endif

test-internal:
	go generate $(GENERATE_FLAGS) ./...
	go test -v $(RACE) -coverprofile=coverage-internal.txt \
	$$(go list ./internal/... | grep -v /core)

test-core:
	go test -v $(RACE) -coverprofile=coverage-core.txt ./internal/core

test: test-internal test-core

define DOCKERFILE_TEST_32
ARG ARCH
FROM $$ARCH/$(BASE_IMAGE)
RUN apk add --no-cache make gcc musl-dev
WORKDIR /s
COPY go.mod go.sum ./
RUN go mod download
endef
export DOCKERFILE_TEST_32

test-32:
	go generate ./internal/dashboard
	echo "$$DOCKERFILE_TEST_32" | docker build -q . -f - -t temp --build-arg ARCH=i386
	docker run --rm \
	-v "$(shell pwd):/s" \
	temp \
	make test GENERATE_FLAGS="-skip npm"
