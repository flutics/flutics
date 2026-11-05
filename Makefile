.PHONY: hooks release e2e-docker
hooks:
	@./scripts/install-git-hooks.sh

release:
	@./scripts/release.sh

e2e-docker:
	@./scripts/e2e-docker.sh
