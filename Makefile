.PHONY: hooks release e2e-docker check test-pkg test-db
hooks:
	@./scripts/install-git-hooks.sh

check:
	@sh scripts/check.sh

test-pkg:
	@PKGS="$(PKGS)" sh scripts/check.sh

test-db:
	@PKGS="$(PKGS)" bash scripts/test-db.sh

release:
	@./scripts/release.sh

e2e-docker:
	@./scripts/e2e-docker.sh
