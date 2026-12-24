VERSION ?= $(strip $(shell cat VERSION.txt))
RELEASE_DATE ?= $(shell date +%Y-%m-%d)
GO ?= go
SWIFTC ?= swiftc
KEYCHAIN_INFO_FLAGS = -Xlinker -sectcreate -Xlinker __TEXT -Xlinker __info_plist -Xlinker native/JanusKeychain-Info.plist
-include signing.local.mk
CODE_SIGN_IDENTITY ?= -
SWIFT_TARGET ?= $(shell uname -m)-apple-macosx14.0

.PHONY: build build-universal sqlite-worker package-mobile test test-native clean package
build: build/libexec/janus-keychain build/libexec/janus-keychain-migrate
	mkdir -p build/bin build/libexec build/share/janus
	$(GO) build -trimpath -ldflags '-X github.com/leo1394/homebrew-janus/internal/metadata.Version=$(VERSION) -X github.com/leo1394/homebrew-janus/internal/metadata.Date=$(RELEASE_DATE)' -o build/bin/.janus-new ./cmd/janus
	codesign --force --sign "$(CODE_SIGN_IDENTITY)" --options runtime --identifier com.janus.ai.confidential.cli build/bin/.janus-new
	codesign --verify --strict build/bin/.janus-new
	mv -f build/bin/.janus-new build/bin/janus
	cp install.sh build/share/janus/install.sh
	cd build && shasum -a 256 bin/janus libexec/janus-keychain libexec/janus-keychain-migrate share/janus/install.sh > SHA256SUMS

MOBILE_WORKER = build/mobile/worker-linux-arm64
sqlite-worker:
	mkdir -p build/mobile
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags '-s -w' -o $(MOBILE_WORKER) ./cmd/janus-sqlite-android

package-mobile: sqlite-worker
	GO="$(GO)" bash scripts/package-mobile.sh "$(VERSION)" "$(CODE_SIGN_IDENTITY)"

build/libexec/janus-keychain: native/JanusKeychain-Info.plist native/KeychainPolicy.swift native/IdentityMigration.swift native/AgentIcons.swift native/AgentVerification.swift native/CredentialInput.swift native/DatabaseCredential.swift native/ApprovalPolicy.swift native/DualApproval.swift native/SelectorInputSource.swift native/main.swift Makefile $(wildcard signing.local.mk)
	mkdir -p build/libexec
	$(SWIFTC) -O $(KEYCHAIN_INFO_FLAGS) -target $(SWIFT_TARGET) -module-cache-path $(CURDIR)/build/module-cache native/KeychainPolicy.swift native/IdentityMigration.swift native/AgentIcons.swift native/AgentVerification.swift native/CredentialInput.swift native/DatabaseCredential.swift native/ApprovalPolicy.swift native/DualApproval.swift native/SelectorInputSource.swift native/main.swift -o build/libexec/.janus-keychain-new -framework AppKit -framework Security -framework LocalAuthentication
	codesign --force --sign "$(CODE_SIGN_IDENTITY)" --options runtime --identifier com.janus.ai.confidential.cli.keychain build/libexec/.janus-keychain-new
	codesign --verify --strict build/libexec/.janus-keychain-new
	mv -f build/libexec/.janus-keychain-new build/libexec/janus-keychain

build/libexec/janus-keychain-migrate: native/KeychainPolicy.swift native/IdentityMigration.swift native/AgentIcons.swift native/AgentVerification.swift native/CredentialInput.swift native/DatabaseCredential.swift native/ApprovalPolicy.swift native/DualApproval.swift native/SelectorInputSource.swift native/main.swift Makefile $(wildcard signing.local.mk)
	mkdir -p build/libexec
	$(SWIFTC) -O -D JANUS_IDENTITY_MIGRATOR -target $(SWIFT_TARGET) -module-cache-path $(CURDIR)/build/module-cache native/KeychainPolicy.swift native/IdentityMigration.swift native/AgentIcons.swift native/AgentVerification.swift native/CredentialInput.swift native/DatabaseCredential.swift native/ApprovalPolicy.swift native/DualApproval.swift native/SelectorInputSource.swift native/main.swift -o build/libexec/.janus-migrate-new -framework AppKit -framework Security -framework LocalAuthentication
	codesign --force --sign "$(CODE_SIGN_IDENTITY)" --options runtime --identifier com.janus.ai.cli.keychain build/libexec/.janus-migrate-new
	codesign --verify --strict build/libexec/.janus-migrate-new
	mv -f build/libexec/.janus-migrate-new build/libexec/janus-keychain-migrate

test:
	$(GO) test ./...

test-native: test-approval
	python3 ./tests/native/test-credential-input.py
	bash ./tests/native/test-ssh-approval.sh
	bash ./tests/native/test-mysql-approval.sh
	./tests/native/test-acl-relocation.sh "$(CODE_SIGN_IDENTITY)"
	./tests/native/test-migration-caller.sh "$(CODE_SIGN_IDENTITY)"
	bash ./tests/native/test-database-caller.sh "$(CODE_SIGN_IDENTITY)"
	bash ./tests/native/test-website-browser.sh "$(CODE_SIGN_IDENTITY)"

.PHONY: test-approval
test-approval:
	mkdir -p build/module-cache
	$(SWIFTC) -D JANUS_APPROVAL_TEST -target $(SWIFT_TARGET) -module-cache-path $(CURDIR)/build/module-cache native/KeychainPolicy.swift native/IdentityMigration.swift native/AgentIcons.swift native/AgentVerification.swift native/CredentialInput.swift native/DatabaseCredential.swift native/ApprovalPolicy.swift native/DualApproval.swift native/SelectorInputSource.swift native/tests/DualApprovalTests.swift native/main.swift -o build/approval-tests -framework AppKit -framework Security -framework LocalAuthentication
	./build/approval-tests

.PHONY: gateway-mac package-approval
package-approval: build/libexec/janus-keychain
	GO="$(GO)" bash scripts/package-approval.sh "$(CODE_SIGN_IDENTITY)" "$(VERSION)" "$(RELEASE_DATE)"

gateway-mac: package-approval
	mkdir -p build/gateway/mac
	cd build/approval-plugin/mac && cp janus janus-keychain janus-approval ../../gateway/mac/
	cp deploy/approval/macos/install-gateway.sh build/gateway/mac/install.sh
	cd build/gateway/mac && shasum -a 256 janus janus-keychain janus-approval > gateway.sha256

.PHONY: package-approval-assets
package-approval-assets:
	GO="$(GO)" bash scripts/package-approval-assets.sh "$(CODE_SIGN_IDENTITY)" "$(VERSION)" "$(RELEASE_DATE)"

.PHONY: package-native-assets verify-native-assets
package-native-assets: package-mobile package-approval-assets
	mkdir -p build/native-assets/public build/native-assets/notarize
	python3 scripts/stage-mobile.py build/native-assets/public build/native-assets/notarize "$(VERSION)"
	python3 scripts/stage-approval.py build/native-assets/public build/native-assets/notarize "$(VERSION)"

verify-native-assets:
	JANUS_TEST_UBUNTU_RELEASE="$(NATIVE_STAGE)" $(GO) test -count=1 -run '^TestPublishedUbuntuBundles$$' ./internal/upgrade
	JANUS_TEST_NOTARIZED_CORE="$(NATIVE_STAGE)/payload/bin/janus" JANUS_TEST_MOBILE_ARCHIVE="$(NATIVE_STAGE)/janus-mobile_$(VERSION)_darwin_$(shell uname -m).tar.gz" $(GO) test -count=1 -run '^TestPackagedMobile$$' ./internal/plugin

package: build-universal package-mobile package-approval-assets
	./scripts/package.sh $(VERSION)

clean:
	rm -rf build dist

# Build both slices without running Intel binaries or requiring an Intel host.
build-universal:
	mkdir -p build/bin build/libexec build/share/janus build/slices
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags '-s -w -X github.com/leo1394/homebrew-janus/internal/metadata.Version=$(VERSION) -X github.com/leo1394/homebrew-janus/internal/metadata.Date=$(RELEASE_DATE)' -o build/slices/janus-arm64 ./cmd/janus
	GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags '-s -w -X github.com/leo1394/homebrew-janus/internal/metadata.Version=$(VERSION) -X github.com/leo1394/homebrew-janus/internal/metadata.Date=$(RELEASE_DATE)' -o build/slices/janus-x86_64 ./cmd/janus
	$(SWIFTC) -O $(KEYCHAIN_INFO_FLAGS) -target arm64-apple-macosx14.0 -module-cache-path $(CURDIR)/build/module-cache native/KeychainPolicy.swift native/IdentityMigration.swift native/AgentIcons.swift native/AgentVerification.swift native/CredentialInput.swift native/DatabaseCredential.swift native/ApprovalPolicy.swift native/DualApproval.swift native/SelectorInputSource.swift native/main.swift -o build/slices/helper-arm64 -framework AppKit -framework Security -framework LocalAuthentication
	$(SWIFTC) -O $(KEYCHAIN_INFO_FLAGS) -target x86_64-apple-macosx14.0 -module-cache-path $(CURDIR)/build/module-cache native/KeychainPolicy.swift native/IdentityMigration.swift native/AgentIcons.swift native/AgentVerification.swift native/CredentialInput.swift native/DatabaseCredential.swift native/ApprovalPolicy.swift native/DualApproval.swift native/SelectorInputSource.swift native/main.swift -o build/slices/helper-x86_64 -framework AppKit -framework Security -framework LocalAuthentication
	$(SWIFTC) -O -D JANUS_IDENTITY_MIGRATOR -target arm64-apple-macosx14.0 -module-cache-path $(CURDIR)/build/module-cache native/KeychainPolicy.swift native/IdentityMigration.swift native/AgentIcons.swift native/AgentVerification.swift native/CredentialInput.swift native/DatabaseCredential.swift native/ApprovalPolicy.swift native/DualApproval.swift native/SelectorInputSource.swift native/main.swift -o build/slices/migrate-arm64 -framework AppKit -framework Security -framework LocalAuthentication
	$(SWIFTC) -O -D JANUS_IDENTITY_MIGRATOR -target x86_64-apple-macosx14.0 -module-cache-path $(CURDIR)/build/module-cache native/KeychainPolicy.swift native/IdentityMigration.swift native/AgentIcons.swift native/AgentVerification.swift native/CredentialInput.swift native/DatabaseCredential.swift native/ApprovalPolicy.swift native/DualApproval.swift native/SelectorInputSource.swift native/main.swift -o build/slices/migrate-x86_64 -framework AppKit -framework Security -framework LocalAuthentication
	lipo -create build/slices/janus-arm64 build/slices/janus-x86_64 -output build/bin/janus
	lipo -create build/slices/migrate-arm64 build/slices/migrate-x86_64 -output build/libexec/janus-keychain-migrate
	codesign --force --sign "$(CODE_SIGN_IDENTITY)" --options runtime --identifier com.janus.ai.cli.keychain build/libexec/janus-keychain-migrate
	codesign --force --sign "$(CODE_SIGN_IDENTITY)" --options runtime --identifier com.janus.ai.confidential.cli build/bin/janus
	lipo -create build/slices/helper-arm64 build/slices/helper-x86_64 -output build/libexec/janus-keychain
	codesign --force --sign "$(CODE_SIGN_IDENTITY)" --options runtime --identifier com.janus.ai.confidential.cli.keychain build/libexec/janus-keychain
	codesign --verify --strict --all-architectures build/libexec/janus-keychain
	codesign --verify --strict --all-architectures build/libexec/janus-keychain-migrate
	codesign --verify --strict --all-architectures build/bin/janus
	cp install.sh build/share/janus/install.sh
	cd build && shasum -a 256 bin/janus libexec/janus-keychain libexec/janus-keychain-migrate share/janus/install.sh > SHA256SUMS

.PHONY: package-linux-ssh
LINUX_ARCH ?= amd64
SSH_OUT = build/linux-ssh/$(LINUX_ARCH)/package
package-linux-ssh:
	mkdir -p $(SSH_OUT)
	APPROVAL_BUILD_DIR=build/ssh-stage/$(LINUX_ARCH) APPROVAL_PLATFORMS=ubuntu GO="$(GO)" LINUX_ARCH="$(LINUX_ARCH)" bash scripts/package-approval.sh - "$(VERSION)" "$(RELEASE_DATE)"
	cd build/ssh-stage/$(LINUX_ARCH)/ubuntu && cp janus janus-approval janus-approval-core janus-approval.service janus-approval-core.service janus-approval.socket checksums install.sh $(CURDIR)/$(SSH_OUT)/
	cd $(SSH_OUT) && shasum -a 256 -c checksums
