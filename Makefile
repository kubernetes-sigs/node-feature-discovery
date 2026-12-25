.PHONY: all test templates yamls build build-% install-crds
.FORCE:

GO_CMD ?= go
GO_FMT ?= gofmt
KUSTOMIZE = $(PROJECT_DIR)/bin/kustomize

IMAGE_BUILD_CMD ?= docker build
IMAGE_BUILD_EXTRA_OPTS ?=
IMAGE_PUSH_CMD ?= docker push
CONTAINER_RUN_CMD ?= docker run
BUILDER_IMAGE ?= golang:1.27-trixie
BASE_IMAGE_FULL ?= debian:trixie-slim
BASE_IMAGE_MINIMAL ?= scratch

# Docker base command for working with html documentation.
# Use host networking because 'jekyll serve' is stupid enough to use the
# same site url than the "host" it binds to. Thus, all the links will be
# broken if we'd bind to 0.0.0.0
RUBY_IMAGE_VERSION := 3.4
TOOOLCHAIN_MODE ?= $(shell $(GO_CMD) env GOVERSION)+auto
JEKYLL_ENV ?= development
SITE_BUILD_CMD := $(CONTAINER_RUN_CMD) --rm -i -u "`id -u`:`id -g`" \
	$(shell [ -t 0 ] && echo '-t') \
	-e JEKYLL_ENV=$(JEKYLL_ENV) \
	-e JEKYLL_GITHUB_TOKEN="$$JEKYLL_GITHUB_TOKEN" \
	$(shell [ "$(JEKYLL_ENV)" = "development" ] && echo '-e PAGES_DISABLE_NETWORK=1') \
	--volume="$$PWD/docs:/work" \
	--volume="$$PWD/docs/vendor/bundle:/usr/local/bundle" \
	-w /work \
	--network=host ruby:$(RUBY_IMAGE_VERSION)
SITE_BASEURL ?=
SITE_DESTDIR ?= _site
JEKYLL_OPTS := -d '$(SITE_DESTDIR)' $(if $(SITE_BASEURL),-b '$(SITE_BASEURL)',)

# Image builds pass VERSION explicitly because .git is outside the build context.
ifneq ($(origin VERSION),command line)
VERSION := $(shell git describe --tags --dirty --always --match "v*")
endif

CHART_VERSION ?= $(shell echo $(VERSION) | cut -c2-)
CHART_EXTRA_VERSIONS ?=
OPERATOR_HELM_CHART_DIR := deployment/helm/nfd-operator
# helm-unittest v1.1.0 and later need Helm v3.18.0 or later
HELM_UNITTEST_VERSION ?= v1.2.1

IMAGE_REGISTRY ?= registry.k8s.io/nfd
IMAGE_TAG_NAME ?= $(VERSION)
IMAGE_EXTRA_TAG_NAMES ?=

IMAGE_NAME := node-feature-discovery
IMAGE_REPO := $(IMAGE_REGISTRY)/$(IMAGE_NAME)
IMAGE_TAG := $(IMAGE_REPO):$(IMAGE_TAG_NAME)
IMAGE_EXTRA_TAGS := $(foreach tag,$(IMAGE_EXTRA_TAG_NAMES),$(IMAGE_REPO):$(tag))

K8S_NAMESPACE ?= node-feature-discovery

# Operator images and deployment are separate from the operand.
# Set OPERATOR_VERSION for operator releases. Development builds identify the
# commit without using the operand's release tags. Keep VERSION=... compatible
# with the original operator build and the Dockerfile's version argument.
ifeq ($(origin OPERATOR_VERSION),undefined)
ifeq ($(origin VERSION),command line)
OPERATOR_VERSION := $(VERSION)
else
OPERATOR_VERSION := $(shell git describe --always --dirty --exclude='*')
endif
endif
OPERATOR_IMAGE_REPO ?= $(IMAGE_REGISTRY)/node-feature-discovery-operator
OPERATOR_IMAGE_TAG_NAME ?= $(OPERATOR_VERSION)
OPERATOR_IMAGE_TAG ?= $(OPERATOR_IMAGE_REPO):$(OPERATOR_IMAGE_TAG_NAME)
OPERATOR_IMAGE_EXTRA_TAGS := $(foreach tag,$(IMAGE_EXTRA_TAG_NAMES),$(OPERATOR_IMAGE_REPO):$(tag))
# The operator binary is built with CGO_ENABLED=0 and needs no libc or
# OpenSSL, so the prod image uses distroless/static. Both bases follow the
# Debian release of the operand image (BASE_IMAGE_FULL).
OPERATOR_BASE_IMAGE_DEBUG ?= debian:trixie-slim
OPERATOR_BASE_IMAGE_PROD ?= gcr.io/distroless/static-debian13

PROJECT_DIR := $(shell dirname $(abspath $(lastword $(MAKEFILE_LIST))))
OPERATOR_GOOS ?= linux
OPERATOR_BIN ?= bin/node-feature-discovery-operator
OPERATOR_MAIN_PACKAGE ?= ./cmd/nfd-operator
OPERATOR_LDFLAGS ?= -ldflags "-s -w -X main.version=$(OPERATOR_VERSION)"
OPERATOR_PACKAGES := ./api/operator/... ./cmd/nfd-operator/... ./internal/operator/...
OPERATOR_TESTS ?= $(OPERATOR_PACKAGES)
CRD_OPTIONS ?= "crd"
CONTROLLER_GEN = $(PROJECT_DIR)/bin/controller-gen

# Operator bundle versions must be supplied explicitly; repository tags belong
# to the operand. For releases, set OPERATOR_VERSION and BUNDLE_VERSION.
BUNDLE_VERSION ?=
BUNDLE_IMG ?= controller-bundle:$(OPERATOR_VERSION)
ifneq ($(origin CHANNELS), undefined)
BUNDLE_CHANNELS := --channels=$(CHANNELS)
endif
ifneq ($(origin DEFAULT_CHANNEL), undefined)
BUNDLE_DEFAULT_CHANNEL := --default-channel=$(DEFAULT_CHANNEL)
endif
BUNDLE_METADATA_OPTS ?= $(BUNDLE_CHANNELS) $(BUNDLE_DEFAULT_CHANNEL)

OPERATOR_IMAGE_BUILD_ARGS = -f Dockerfile.operator \
                           --build-arg VERSION=$(OPERATOR_VERSION) \
                           --build-arg BUILDER_IMAGE=$(BUILDER_IMAGE) \
                           --build-arg BASE_IMAGE_DEBUG=$(OPERATOR_BASE_IMAGE_DEBUG) \
                           --build-arg BASE_IMAGE_PROD=$(OPERATOR_BASE_IMAGE_PROD)

# Preserve the operator's documentation recipes using this repository's docs.
# The shared Gemfile.lock requires Ruby >= 3.2, so use the current Ruby image.
OPERATOR_RUBY_IMAGE_VERSION ?= $(RUBY_IMAGE_VERSION)
OPERATOR_SITE_BUILD_CMD := $(CONTAINER_RUN_CMD) --rm -i -u "`id -u`:`id -g`" \
	$(shell [ -t 0 ] && echo '-t') \
	-e JEKYLL_ENV=$(JEKYLL_ENV) \
	-e JEKYLL_GITHUB_TOKEN="$$JEKYLL_GITHUB_TOKEN" \
	$(shell [ "$(JEKYLL_ENV)" = "development" ] && echo '-e PAGES_DISABLE_NETWORK=1') \
	--volume="$$PWD/docs:/work" \
	--volume="$$PWD/docs/vendor/bundle:/usr/local/bundle" \
	-w /work \
	--network=host ruby:$(OPERATOR_RUBY_IMAGE_VERSION)

OPENSHIFT ?=

# We use different mount prefix for local and container builds.
# Take CONTAINER_HOSTMOUNT_PREFIX from HOSTMOUNT_PREFIX if only the latter is specified
ifdef HOSTMOUNT_PREFIX
    CONTAINER_HOSTMOUNT_PREFIX := $(HOSTMOUNT_PREFIX)
else
    CONTAINER_HOSTMOUNT_PREFIX := /host-
endif
HOSTMOUNT_PREFIX ?= /

KUBECONFIG ?= ${HOME}/.kube/config
E2E_TEST_CONFIG ?=
E2E_PULL_IF_NOT_PRESENT ?= false
E2E_TEST_FULL_IMAGE ?= false
E2E_GINKGO_LABEL_FILTER ?=

BUILD_FLAGS = -tags osusergo,netgo \
              -ldflags "-s -w -extldflags=-static -X sigs.k8s.io/node-feature-discovery/pkg/version.version=$(VERSION) -X sigs.k8s.io/node-feature-discovery/pkg/utils/hostpath.pathPrefix=$(HOSTMOUNT_PREFIX)"

# multi-arch build with buildx
IMAGE_ALL_PLATFORMS ?= linux/amd64,linux/arm64,linux/arm/v7,linux/s390x,linux/ppc64le

# enable buildx
ensure-buildx:
	./hack/init-buildx.sh

IMAGE_BUILDX_CMD ?= DOCKER_CLI_EXPERIMENTAL=enabled docker buildx build --builder=nfd-builder --platform=${IMAGE_ALL_PLATFORMS} --progress=auto --pull

IMAGE_BUILD_ARGS = -f Dockerfile.operand \
                --build-arg VERSION=$(VERSION) \
                --build-arg HOSTMOUNT_PREFIX=$(CONTAINER_HOSTMOUNT_PREFIX) \
                --build-arg BUILDER_IMAGE=$(BUILDER_IMAGE) \
                --build-arg BASE_IMAGE_FULL=$(BASE_IMAGE_FULL) \
                --build-arg BASE_IMAGE_MINIMAL=$(BASE_IMAGE_MINIMAL)

IMAGE_BUILD_ARGS_FULL = --target full \
                        -t $(IMAGE_TAG)-full \
                        $(foreach tag,$(IMAGE_EXTRA_TAGS),-t $(tag)-full) \
                        $(IMAGE_BUILD_EXTRA_OPTS) ./

IMAGE_BUILD_ARGS_MINIMAL = --target minimal \
                           -t $(IMAGE_TAG) \
                           -t $(IMAGE_TAG)-minimal \
                           $(foreach tag,$(IMAGE_EXTRA_TAGS),-t $(tag) -t $(tag)-minimal) \
                           $(IMAGE_BUILD_EXTRA_OPTS) ./

all: image

BUILD_BINARIES := nfd-master nfd-worker nfd-topology-updater nfd-gc kubectl-nfd nfd

build-%:
	CGO_ENABLED=0 $(GO_CMD) build -v -o bin/ $(BUILD_FLAGS) ./cmd/$*

build:	$(foreach bin, $(BUILD_BINARIES), build-$(bin))

install-%:
	$(GO_CMD) install -v $(BUILD_FLAGS) ./cmd/$*

install:	$(foreach bin, $(BUILD_BINARIES), install-$(bin))

image: yamls
	$(IMAGE_BUILD_CMD) $(IMAGE_BUILD_ARGS) $(IMAGE_BUILD_ARGS_FULL)
	$(IMAGE_BUILD_CMD) $(IMAGE_BUILD_ARGS) $(IMAGE_BUILD_ARGS_MINIMAL)

image-all: ensure-buildx yamls
# --load : not implemented yet, see: https://github.com/docker/buildx/issues/59
	$(IMAGE_BUILDX_CMD) $(IMAGE_BUILD_ARGS) $(IMAGE_BUILD_ARGS_FULL)
	$(IMAGE_BUILDX_CMD) $(IMAGE_BUILD_ARGS) $(IMAGE_BUILD_ARGS_MINIMAL)

# Local cross-build smoke test for the full release matrix. Does NOT push;
# does NOT --load. Exits non-zero on the first platform and target that fails
# to build. It builds both targets because the full stage runs apt-get, under
# QEMU on a foreign platform. Use to reproduce CI cross-build issues locally;
# leaves images named nfd-cross-test:<plat>-<target> in the local cache for
# inspection (run `docker image prune` or `docker rmi nfd-cross-test:*` to
# clean up).
#
# This recipe re-spells the docker buildx flags from IMAGE_BUILDX_CMD
# rather than reusing the variable because IMAGE_BUILDX_CMD bakes in
# --platform=$(IMAGE_ALL_PLATFORMS) (multi-arch in one invocation), and
# we need a per-platform single-arch loop here. Keep the flags in sync
# with IMAGE_BUILDX_CMD (line 78) if either changes. --pull is preserved
# to match CI behaviour (fresh base images per smoke run).
image-cross-test: ensure-buildx yamls
	@for plat in $$(echo $(IMAGE_ALL_PLATFORMS) | tr , ' '); do \
	  for target in full minimal; do \
	    echo "===> $$plat $$target"; \
	    DOCKER_CLI_EXPERIMENTAL=enabled docker buildx build \
	      --builder=nfd-builder --platform=$$plat --progress=auto --pull \
	      $(IMAGE_BUILD_ARGS) --target $$target \
	      -t nfd-cross-test:$$(echo $$plat | tr / -)-$$target . \
	      || { echo "FAIL $$plat $$target"; exit 1; }; \
	  done; \
	done

# clean NFD labels on all nodes
# devel only
deploy-prune:
	kubectl apply -k deployment/overlays/prune/
	kubectl wait --for=condition=complete job -l app=nfd -n node-feature-discovery
	kubectl delete -k deployment/overlays/prune/

yamls:
	@./hack/kustomize.sh $(K8S_NAMESPACE) $(IMAGE_REPO) $(IMAGE_TAG_NAME)

deploy: yamls
	kubectl apply -k .

.PHONY: all-operator build-operator run-operator go_mod-operator
.SILENT: go_mod-operator
all-operator: build-operator

go_mod-operator:
	@$(GO_CMD) mod download

build-operator: go_mod-operator
	GOOS=$(OPERATOR_GOOS) GO111MODULE=on CGO_ENABLED=0 $(GO_CMD) build \
	    -o "$(OPERATOR_BIN)" $(OPERATOR_LDFLAGS) $(OPERATOR_MAIN_PACKAGE)

run-operator: generate-operator fmt-operator vet-operator manifests-operator
	$(GO_CMD) run $(OPERATOR_MAIN_PACKAGE)

.PHONY: test-operator unit-test-operator fmt-operator vet-operator verify-operator verify-gofmt-operator ci-lint-operator
test-operator: generate-operator fmt-operator vet-operator manifests-operator
	$(GO_CMD) test $(OPERATOR_PACKAGES) -coverprofile cover.out

unit-test-operator: vet-operator
	$(GO_CMD) test $(OPERATOR_TESTS) -coverprofile cover.out

fmt-operator:
	@$(GO_FMT) -w -l $$(find api/operator cmd/nfd-operator internal/operator -name '*.go')

vet-operator:
	$(GO_CMD) vet $(OPERATOR_PACKAGES)

verify-operator: verify-gofmt-operator ci-lint-operator

verify-gofmt-operator:
	@out=`$(GO_FMT) -l -d $$(find api/operator cmd/nfd-operator internal/operator -name '*.go')`; \
	if [ -n "$$out" ]; then echo "$$out"; exit 1; fi

ci-lint-operator:
	golangci-lint run --timeout 5m0s $(OPERATOR_PACKAGES)

.PHONY: manifests-operator generate-operator
# RBAC is maintained by hand, as in the operator repository.
manifests-operator: controller-gen
	$(CONTROLLER_GEN) $(CRD_OPTIONS) webhook paths="./api/operator/..." \
	    output:crd:artifacts:config=deployment/operator/config/crd/bases

generate-operator: controller-gen mockgen
	$(CONTROLLER_GEN) object:headerFile="hack/boilerplate.go.txt" paths="./api/operator/..."
	PATH=$(PROJECT_DIR)/bin:$$PATH $(GO_CMD) generate $(OPERATOR_PACKAGES)

.PHONY: image-operator image-debug-operator push-operator push-debug-operator
image-operator:
	$(IMAGE_BUILD_CMD) $(OPERATOR_IMAGE_BUILD_ARGS) --target prod \
	    -t $(OPERATOR_IMAGE_TAG) \
	    $(foreach tag,$(OPERATOR_IMAGE_EXTRA_TAGS),-t $(tag)) \
	    $(IMAGE_BUILD_EXTRA_OPTS) ./

image-debug-operator:
	$(IMAGE_BUILD_CMD) $(OPERATOR_IMAGE_BUILD_ARGS) --target debug \
	    -t $(OPERATOR_IMAGE_TAG)-debug \
	    $(foreach tag,$(OPERATOR_IMAGE_EXTRA_TAGS),-t $(tag)-debug) \
	    $(IMAGE_BUILD_EXTRA_OPTS) ./

push-operator:
	$(IMAGE_PUSH_CMD) $(OPERATOR_IMAGE_TAG)
	for tag in $(OPERATOR_IMAGE_EXTRA_TAGS); do $(IMAGE_PUSH_CMD) $$tag; done

push-debug-operator:
	$(IMAGE_PUSH_CMD) $(OPERATOR_IMAGE_TAG)-debug
	for tag in $(OPERATOR_IMAGE_EXTRA_TAGS); do $(IMAGE_PUSH_CMD) $$tag-debug; done

.PHONY: install-operator uninstall-operator
install-operator: manifests-operator kustomize
	$(KUSTOMIZE) build deployment/operator/config/crd | kubectl apply -f -

uninstall-operator: manifests-operator kustomize
	$(KUSTOMIZE) build deployment/operator/config/crd | kubectl delete -f -

clean-operator-manifests = (cd deployment/operator/config/manager && $(KUSTOMIZE) edit set image controller=registry.k8s.io/nfd/node-feature-discovery-operator:0.4.2)

# Keep the operator repository's edit, deploy and reset workflow.
.PHONY: deploy-operator undeploy-operator
deploy-operator: kustomize
	cd $(PROJECT_DIR)/deployment/operator/config/manager && \
	    $(KUSTOMIZE) edit set image controller=$(OPERATOR_IMAGE_TAG)
	$(KUSTOMIZE) build deployment/operator/config/default | kubectl apply -f -
	@$(call clean-operator-manifests)

undeploy-operator:
	$(KUSTOMIZE) build deployment/operator/config/default | kubectl delete -f -

.PHONY: clean-operator clean-labels-operator
clean-operator:
	$(GO_CMD) clean $(OPERATOR_PACKAGES)
	rm -f "$(OPERATOR_BIN)"

clean-labels-operator:
	kubectl get no -o yaml | sed -e '/^\s*nfd.node.kubernetes.io/d' -e '/^\s*feature.node.kubernetes.io/d' | kubectl replace -f -

.PHONY: mdlint-operator site-build-operator site-serve-operator
mdlint-operator:
	$(CONTAINER_RUN_CMD) -u "`id -u`:`id -g`" \
	--rm \
	--volume "$${PWD}:/workdir:ro,z" \
	--workdir /workdir \
	ruby:slim \
	/workdir/scripts/test-infra/mdlint.sh

site-build-operator:
	@mkdir -p docs/vendor/bundle
	$(OPERATOR_SITE_BUILD_CMD) sh -c "bundle plugin install bundler-override && bundle install && jekyll build $(JEKYLL_OPTS)"

site-serve-operator:
	@mkdir -p docs/vendor/bundle
	$(OPERATOR_SITE_BUILD_CMD) sh -c "bundle plugin install bundler-override && bundle install && jekyll serve $(JEKYLL_OPTS) -H 127.0.0.1"

.PHONY: controller-gen mockgen kustomize
controller-gen:
	@GOBIN=$(PROJECT_DIR)/bin GO111MODULE=on $(GO_CMD) install sigs.k8s.io/controller-tools/cmd/controller-gen@v0.18.0

mockgen:
	@GOBIN=$(PROJECT_DIR)/bin GO111MODULE=on $(GO_CMD) install go.uber.org/mock/mockgen@v0.6.0

kustomize:
	@GOBIN=$(PROJECT_DIR)/bin GO111MODULE=on $(GO_CMD) install sigs.k8s.io/kustomize/kustomize/v5@v5.8.1

# Download operator-sdk locally if necessary.
# v1.37.0 is the last release with the go.kubebuilder.io/v3 plugin that
# PROJECT declares; v1.38.0 removed the go/v2 and go/v3 layouts.
# The binary is checked against the SHA-256 from that release's checksums.txt,
# pinned here so a changed download is rejected. Update the sums with the
# version.
OPERATOR_SDK_VERSION ?= v1.37.0
OPERATOR_SDK_SHA256_linux_amd64 = 20da1fcba9ef70b1e23283ae820a2c3387b529f04ce09cf318597b33f5d59a52
OPERATOR_SDK_SHA256_linux_arm64 = df746275d76c0570f00de57128a063e1118dd67c7235a12cb84d7e0ade93098a
OPERATOR_SDK_SHA256_darwin_amd64 = ca3e4028cd62f21f4ed988907b884be530098e7c40523e89046dd8c5b0178eb9
OPERATOR_SDK_SHA256_darwin_arm64 = 2a58cd10865655937c3a298368b45379937e18be205f8cb429a4a1c51a5f92af
OPERATOR_SDK_PLATFORM = $(shell $(GO_CMD) env GOOS)_$(shell $(GO_CMD) env GOARCH)
OPERATOR_SDK_SHA256 = $(OPERATOR_SDK_SHA256_$(OPERATOR_SDK_PLATFORM))
OPERATOR_SDK = $(PROJECT_DIR)/bin/operator-sdk
.PHONY: operator-sdk
operator-sdk:
	@test -x $(OPERATOR_SDK) && $(OPERATOR_SDK) version | grep -q '"$(OPERATOR_SDK_VERSION)"' || { \
		set -e; \
		test -n "$(OPERATOR_SDK_SHA256)" || { echo "no pinned operator-sdk checksum for $(OPERATOR_SDK_PLATFORM)" >&2; exit 1; }; \
		mkdir -p $(PROJECT_DIR)/bin; \
		curl -sSfL -o $(OPERATOR_SDK).download https://github.com/operator-framework/operator-sdk/releases/download/$(OPERATOR_SDK_VERSION)/operator-sdk_$(OPERATOR_SDK_PLATFORM); \
		sum=$$( (sha256sum $(OPERATOR_SDK).download 2>/dev/null || shasum -a 256 $(OPERATOR_SDK).download) | cut -d' ' -f1); \
		if [ "$$sum" != "$(OPERATOR_SDK_SHA256)" ]; then \
			rm -f $(OPERATOR_SDK).download; \
			echo "operator-sdk checksum mismatch: got $$sum, want $(OPERATOR_SDK_SHA256)" >&2; exit 1; \
		fi; \
		chmod +x $(OPERATOR_SDK).download; mv -f $(OPERATOR_SDK).download $(OPERATOR_SDK); }

.PHONY: bundle-operator bundle-build-operator bundle-push-operator
bundle-operator: manifests-operator kustomize operator-sdk
	@test -n "$(BUNDLE_VERSION)" || { echo "Set BUNDLE_VERSION to the operator release version (without a v prefix)." >&2; exit 1; }
	# The SDK parses the base CSV before applying --version; master is not valid.
	sed -i.bak 's/^  version: .*/  version: $(BUNDLE_VERSION)/' deployment/operator/config/manifests/bases/nfd-operator.clusterserviceversion.yaml
	rm -f deployment/operator/config/manifests/bases/nfd-operator.clusterserviceversion.yaml.bak
	cd deployment/operator && $(OPERATOR_SDK) generate kustomize manifests -q --apis-dir ../../api/operator
	cd deployment/operator/config/manager && $(KUSTOMIZE) edit set image controller=$(OPERATOR_IMAGE_TAG)
	# The SDK writes nfd-operator.clusterserviceversion.yaml; remove the imported
	# CSV under the old package name so the bundle contains only one CSV.
	rm -f deployment/operator/bundle/manifests/node-feature-discovery-operator.clusterserviceversion.yaml
	cd deployment/operator && \
	    $(KUSTOMIZE) build config/manifests | $(OPERATOR_SDK) generate bundle -q \
	        --overwrite --version $(BUNDLE_VERSION) $(BUNDLE_METADATA_OPTS)
	cd deployment/operator && $(OPERATOR_SDK) bundle validate ./bundle

bundle-build-operator:
	$(IMAGE_BUILD_CMD) -f deployment/operator/bundle.Dockerfile -t $(BUNDLE_IMG) deployment/operator

bundle-push-operator:
	$(IMAGE_PUSH_CMD) $(BUNDLE_IMG)

templates:
	@# Need to prepend each line in the sample config with spaces in order to
	@# fit correctly in the configmap spec.
	@sed s'/^/    /' deployment/components/worker-config/nfd-worker.conf.example > nfd-worker.conf.tmp
	@sed s'/^/    /' deployment/components/master-config/nfd-master.conf.example > nfd-master.conf.tmp
	@sed s'/^/    /' deployment/components/topology-updater-config/nfd-topology-updater.conf.example > nfd-topology-updater.conf.tmp
	@# The sed magic below replaces the block of text between the lines with start and end markers
	@start=NFD-MASTER-CONF-START-DO-NOT-REMOVE; \
	end=NFD-MASTER-CONF-END-DO-NOT-REMOVE; \
	sed -e "/$$start/,/$$end/{ /$$start/{ p; r nfd-master.conf.tmp" \
	    -e "}; /$$end/p; d }" -i deployment/helm/node-feature-discovery/values.yaml
	@start=NFD-WORKER-CONF-START-DO-NOT-REMOVE; \
	end=NFD-WORKER-CONF-END-DO-NOT-REMOVE; \
	sed -e "/$$start/,/$$end/{ /$$start/{ p; r nfd-worker.conf.tmp" \
	    -e "}; /$$end/p; d }" -i deployment/helm/node-feature-discovery/values.yaml
	@start=NFD-TOPOLOGY-UPDATER-CONF-START-DO-NOT-REMOVE; \
	end=NFD-TOPOLOGY-UPDATER-CONF-END-DO-NOT-REMOVE; \
	sed -e "/$$start/,/$$end/{ /$$start/{ p; r nfd-topology-updater.conf.tmp" \
		-e "}; /$$end/p; d }" -i deployment/helm/node-feature-discovery/values.yaml
	@rm nfd-master.conf.tmp
	@rm nfd-worker.conf.tmp
	@rm nfd-topology-updater.conf.tmp

generate:
	hack/update_codegen.sh

.PHONY: generate-api-docs
generate-api-docs: generate-api-docs-nfd generate-api-docs-image-compatibility generate-api-docs-operator

.PHONY: generate-api-docs-nfd
generate-api-docs-nfd:
	$(GO_CMD) tool crd-ref-docs \
		--source-path=./api/nfd/v1alpha1 \
		--config=./hack/crd-ref-docs/config.yaml \
		--templates-dir=./hack/crd-ref-docs/templates \
		--max-depth=20 \
		--renderer=markdown \
		--output-path=./docs/reference/generated-nfd-api-reference.md
	@# Add Jekyll front matter for site integration
	@sed -i.bak '1s/^/---\ntitle: "NFD API Reference"\nlayout: default\nsort: 8\n---\n\n/' ./docs/reference/generated-nfd-api-reference.md && rm -f ./docs/reference/generated-nfd-api-reference.md.bak

.PHONY: generate-api-docs-image-compatibility
generate-api-docs-image-compatibility:
	$(GO_CMD) tool crd-ref-docs \
		--source-path=./api/image-compatibility/v1alpha1 \
		--config=./hack/crd-ref-docs/config-image-compatibility.yaml \
		--templates-dir=./hack/crd-ref-docs/templates \
		--max-depth=20 \
		--renderer=markdown \
		--output-path=./docs/reference/generated-image-compatibility-api-reference.md
	@# Add Jekyll front matter for site integration
	@sed -i.bak '1s/^/---\ntitle: "Image Compatibility API Reference"\nlayout: default\nsort: 9\n---\n\n/' ./docs/reference/generated-image-compatibility-api-reference.md && rm -f ./docs/reference/generated-image-compatibility-api-reference.md.bak
	@# Remove trailing blank lines from the generated page
	@awk 'NF { while (n > 0) { print ""; n-- } print; next } { n++ }' ./docs/reference/generated-image-compatibility-api-reference.md > ./docs/reference/generated-image-compatibility-api-reference.md.tmp && mv ./docs/reference/generated-image-compatibility-api-reference.md.tmp ./docs/reference/generated-image-compatibility-api-reference.md

.PHONY: generate-api-docs-operator
generate-api-docs-operator:
	$(GO_CMD) tool crd-ref-docs \
		--source-path=./api/operator/v1 \
		--config=./hack/crd-ref-docs/config.yaml \
		--templates-dir=./hack/crd-ref-docs/templates \
		--max-depth=20 \
		--renderer=markdown \
		--output-path=./docs/reference/generated-operator-api-reference.md
	@# Add Jekyll front matter for site integration
	@sed -i.bak '1s/^/---\ntitle: "NFD Operator API Reference"\nlayout: default\nsort: 10\n---\n\n/' ./docs/reference/generated-operator-api-reference.md && rm -f ./docs/reference/generated-operator-api-reference.md.bak
	@# Remove trailing blank lines from the generated page
	@awk 'NF { while (n > 0) { print ""; n-- } print; next } { n++ }' ./docs/reference/generated-operator-api-reference.md > ./docs/reference/generated-operator-api-reference.md.tmp && mv ./docs/reference/generated-operator-api-reference.md.tmp ./docs/reference/generated-operator-api-reference.md

.PHONY: verify-api-docs
verify-api-docs: generate-api-docs
	@if ! git ls-files --error-unmatch docs/reference/generated-nfd-api-reference.md docs/reference/generated-image-compatibility-api-reference.md docs/reference/generated-operator-api-reference.md >/dev/null 2>&1 || ! git diff --quiet -- docs/reference/generated-nfd-api-reference.md docs/reference/generated-image-compatibility-api-reference.md docs/reference/generated-operator-api-reference.md; then \
		echo "API reference documentation is not up-to-date. Run 'make generate-api-docs' and commit the changes."; \
		exit 1; \
	fi

gofmt:
	@$(GO_FMT) -w -l $$(find . -name '*.go')

gofmt-verify:
	@out=`$(GO_FMT) -w -l -d $$(find . -name '*.go')`; \
	if [ -n "$$out" ]; then \
	    echo "$$out"; \
	    exit 1; \
	fi

ci-lint:
	golangci-lint run --timeout 10m

lint:
	golint -set_exit_status ./...

mdlint:
	${CONTAINER_RUN_CMD} \
	--rm \
	--volume "${PWD}:/workdir:ro,z" \
	--workdir /workdir \
	ruby:slim \
	/workdir/scripts/test-infra/mdlint.sh

.PHONY: helm-generate
helm-generate: helm-lint helm-docs helm-schema

.PHONY: helm-schema
helm-schema:
	cd deployment/helm/node-feature-discovery/ && \
	go tool helm-values-schema-json

.PHONY: helm-docs
helm-docs:
	cd deployment/helm/node-feature-discovery/ && \
	go tool helm-docs \
	    -t README.md.gotmpl -t _metadata.gotmpl -t _templates.gotmpl \
	    --sort-values-order file && \
	go tool helm-docs \
	    -t ../../../docs/deployment/helm.md.gotmpl -t _metadata-site.gotmpl -t _templates.gotmpl \
	    --sort-values-order file \
	    -o ../../../docs/deployment/helm.md

helm-lint:
	helm lint --strict deployment/helm/node-feature-discovery/

.PHONY: install-helm-unittest
install-helm-unittest:
	@helm plugin list | grep -q '^unittest[[:space:]]' || \
	    helm plugin install https://github.com/helm-unittest/helm-unittest --version $(HELM_UNITTEST_VERSION)

.PHONY: helm-unittest
helm-unittest: install-helm-unittest
	helm unittest deployment/helm/node-feature-discovery/

helm-push:
	for v in $(CHART_VERSION) $(CHART_EXTRA_VERSIONS); do \
	    helm package deployment/helm/node-feature-discovery --version $$v --app-version $(IMAGE_TAG_NAME); \
	    helm push node-feature-discovery-$$v.tgz oci://${IMAGE_REGISTRY}/charts; \
	done
	# Push artifacthub.io metadata
	# Ref: https://artifacthub.io/docs/topics/repositories/helm-charts/#oci-support
	oras push \
	    ${IMAGE_REGISTRY}/charts/node-feature-discovery:artifacthub.io \
	    --config /dev/null:application/vnd.cncf.artifacthub.config.v1+yaml \
	    artifacthub-repo.yml:application/vnd.cncf.artifacthub.repository-metadata.layer.v1.yaml

.PHONY: helm-generate-operator helm-schema-operator helm-docs-operator
.PHONY: helm-lint-operator helm-unittest-operator helm-push-operator
helm-generate-operator: helm-schema-operator helm-docs-operator
	$(MAKE) helm-lint-operator

helm-schema-operator:
	cd $(OPERATOR_HELM_CHART_DIR) && \
	go tool helm-values-schema-json

helm-docs-operator:
	cd $(OPERATOR_HELM_CHART_DIR) && \
	go tool helm-docs --sort-values-order file

helm-lint-operator:
	helm lint --strict $(OPERATOR_HELM_CHART_DIR)

helm-unittest-operator: install-helm-unittest
	helm unittest $(OPERATOR_HELM_CHART_DIR)

helm-push-operator:
	set -e; \
	for version in $(CHART_VERSION) $(CHART_EXTRA_VERSIONS); do \
	    helm package "$(OPERATOR_HELM_CHART_DIR)" \
	        --version "$$version" --app-version "$(OPERATOR_IMAGE_TAG_NAME)"; \
	    helm push "nfd-operator-$$version.tgz" "oci://$(IMAGE_REGISTRY)/charts"; \
	done

# TODO: Remove TOOOLCHAIN_MODE variable when fixed in upstream Go toolchain. Ref: https://github.com/golang/go/issues/75031
test:
	GOTOOLCHAIN=${TOOOLCHAIN_MODE} $(GO_CMD) test -covermode=atomic -coverprofile=coverage.out \
	    ./api/operator/... ./cmd/... ./internal/... ./pkg/... ./source/...
	cd api/nfd && GOTOOLCHAIN=${TOOOLCHAIN_MODE} $(GO_CMD) test -covermode=atomic -coverprofile=coverage.out ./...

install-crds:
	@if [ ! -f "${KUBECONFIG}" ]; then echo "[ERR] KUBECONFIG file not found: ${KUBECONFIG}"; exit 1; fi
	kubectl apply -f deployment/base/nfd-crds/nfd-api-crds.yaml

e2e-test:
	@if [ ! -f "${KUBECONFIG}" ]; then echo "[ERR] KUBECONFIG file not found: ${KUBECONFIG}"; exit 1; fi
	$(GO_CMD) test -timeout=1h -v ./test/e2e/ -args \
	    -nfd.repo=$(IMAGE_REPO) -nfd.tag=$(IMAGE_TAG_NAME) \
	    -kubeconfig=$(KUBECONFIG) \
	    -nfd.e2e-config=$(E2E_TEST_CONFIG) \
	    -nfd.pull-if-not-present=$(E2E_PULL_IF_NOT_PRESENT) \
	    -ginkgo.focus="\[k8s-sigs\/node-feature-discovery\]" \
	    -ginkgo.label-filter=$(E2E_GINKGO_LABEL_FILTER) \
	    -ginkgo.v \
	    $(if $(OPENSHIFT),-nfd.openshift,)
	if [ "$(E2E_TEST_FULL_IMAGE)" = "true" ]; then \
	    $(GO_CMD) test -timeout=1h -v ./test/e2e/ -args \
	        -nfd.repo=$(IMAGE_REPO) -nfd.tag=$(IMAGE_TAG_NAME)-full \
	        -kubeconfig=$(KUBECONFIG) \
	        -nfd.e2e-config=$(E2E_TEST_CONFIG) \
	        -nfd.pull-if-not-present=$(E2E_PULL_IF_NOT_PRESENT) \
	        -ginkgo.focus="\[k8s-sigs\/node-feature-discovery\]" \
	        -ginkgo.label-filter=$(E2E_GINKGO_LABEL_FILTER) \
	        -ginkgo.v \
	        $(if $(OPENSHIFT),-nfd.openshift,); \
	fi

push:
	$(IMAGE_PUSH_CMD) $(IMAGE_TAG)
	$(IMAGE_PUSH_CMD) $(IMAGE_TAG)-minimal
	$(IMAGE_PUSH_CMD) $(IMAGE_TAG)-full
	for tag in $(IMAGE_EXTRA_TAGS); do \
	    $(IMAGE_PUSH_CMD) $$tag; \
	    $(IMAGE_PUSH_CMD) $$tag-minimal; \
	    $(IMAGE_PUSH_CMD) $$tag-full; \
	done

push-all: ensure-buildx yamls
	$(IMAGE_BUILDX_CMD) --push $(IMAGE_BUILD_ARGS) $(IMAGE_BUILD_ARGS_FULL)
	$(IMAGE_BUILDX_CMD) --push $(IMAGE_BUILD_ARGS) $(IMAGE_BUILD_ARGS_MINIMAL)

poll-images:
	set -e; \
	tags="$(foreach tag,$(IMAGE_TAG_NAME) $(IMAGE_EXTRA_TAG_NAMES),$(tag) $(tag)-minimal $(tag)-full)" \
	base_url=`echo $(IMAGE_REPO) | sed -e s'!\([^/]*\)!\1/v2!'`; \
	for tag in $$tags; do \
	    image=$(IMAGE_REPO):$$tag \
	    errors=`curl -fsS -X GET https://$$base_url/manifests/$$tag|jq .errors`;  \
	    if [ "$$errors" = "null" ]; then \
	      echo Image $$image found; \
	    else \
	      echo Image $$image not found; \
	      exit 1; \
	    fi; \
	done

site-build:
	@mkdir -p docs/vendor/bundle
	$(SITE_BUILD_CMD) sh -c "bundle install && jekyll build $(JEKYLL_OPTS)"

site-serve:
	@mkdir -p docs/vendor/bundle
	$(SITE_BUILD_CMD) sh -c "bundle install && jekyll serve $(JEKYLL_OPTS) -H 127.0.0.1"

benchmark:
	go test -bench=./pkg/nfd-master -run=^# ./pkg/nfd-master
