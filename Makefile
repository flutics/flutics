.PHONY: hooks release e2e-docker check test-pkg
hooks:
	@./scripts/install-git-hooks.sh

check:
	@sh scripts/check.sh

test-pkg:
	@PKGS="$(PKGS)" sh scripts/check.sh

release:
	@./scripts/release.sh

e2e-docker:
	@./scripts/e2e-docker.sh
