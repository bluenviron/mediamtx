BASE_IMAGE = golang:1.27-alpine3.24
GOLANGCI_LINT_IMAGE = golangci/golangci-lint:v2.15.0
NODE_IMAGE = node:26-alpine3.24

.PHONY: $(shell ls)

help:
	@echo "usage: make [action]"
	@echo ""
	@echo "available actions:"
	@echo ""
	@echo "  format           format code"
	@echo "  test             run tests"
	@echo "  test-32          run tests on a 32-bit system"
	@echo "  test-e2e         run end-to-end tests"
	@echo "  lint             run linters"
	@echo "  binaries         build binaries for all supported platforms"
	@echo "  debs             build .deb packages from binaries"
	@echo "  dockerhub        build and push images to Docker Hub"
	@echo "  apidocs          generate API documentation"
	@echo ""

blank :=
define NL

$(blank)
endef

include scripts/*.mk
