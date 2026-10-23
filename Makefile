.PHONY: hooks release
hooks:
	@./scripts/install-git-hooks.sh

release:
	@./scripts/release.sh
