MB ?= mb
# The link takes the marketplace name from marketplace.yaml, so unlink reads the same name there.
MARKETPLACE := $(shell awk '$$1 == "name:" {print $$2; exit}' marketplace.yaml)

.DEFAULT_GOAL := help
.PHONY: help new dev link unlink build status validate tags release catalog-hash catalog-outdated catalog-update

# help lists every target that has a "## description" on its line, in file order, under the "##@ Group"
# headings. Color only on a terminal and without NO_COLOR (https://no-color.org).
help: ## Show this help
	@color=0; [ -t 1 ] && [ -z "$${NO_COLOR:-}" ] && color=1; \
	awk -v color=$$color 'BEGIN { FS = ":.*## "; if (color) { b = "\033[1m"; t = "\033[36m"; d = "\033[2m"; n = "\033[0m" } \
	    printf "%sUsage:%s make %s<target>%s %s[VAR=value]%s\n", b, n, t, n, d, n } \
	  /^##@ / { printf "\n%s%s%s\n", b, substr($$0, 5), n; next } \
	  /^[a-zA-Z0-9][a-zA-Z0-9_-]*:.*## / { printf "  %s%-17s%s %s\n", t, $$1, n, $$2 }' $(MAKEFILE_LIST)

##@ Plugins

new: ## Create a plugin with mb plugins new: make new NAME=<name> [TEMPLATE=sh|python|node|go]
	@test -n "$(NAME)" || { echo "usage: make new NAME=<name> [TEMPLATE=sh|python|node|go]" >&2; exit 2; }
	$(MB) plugins new "$(NAME)" $(if $(TEMPLATE),--template "$(TEMPLATE)") --dir . --marketplace

##@ Develop

dev: link ## Same as make link

# Build first: if it fails, the current link stays. mb refuses to link a name twice, so an existing
# link is removed before.
link: build ## Build the compiled plugins for this machine and link this folder, again if already linked
	@if $(MB) plugins marketplace list | awk -v n="$(MARKETPLACE)" '$$1 == n && $$2 == "linked" { f = 1 } END { exit !f }'; then \
	  $(MB) plugins marketplace unlink "$(MARKETPLACE)" || exit 1; \
	fi
	$(MB) plugins marketplace link .

unlink: ## Remove the link (installed plugins stay)
	$(MB) plugins marketplace unlink "$(MARKETPLACE)"

# A linked plugin only needs the binary of this machine. PLATFORMS on the command line overrides the
# list in the plugin's Makefile, so the plugin Makefiles stay as mb plugins new writes them.
build: ## Build the compiled plugins for this machine only
	@platform=$$(go env GOOS)/$$(go env GOARCH) || exit 1; \
	for mk in plugins/*/Makefile; do \
	  [ -f "$$mk" ] || continue; \
	  echo "building $$(dirname "$$mk") for $$platform"; \
	  $(MAKE) --no-print-directory -C "$$(dirname "$$mk")" release PLATFORMS="$$platform" || exit 1; \
	done

status: ## List the plugins and whether each runs linked or installed
	$(MB) plugins list

##@ Release

validate: ## Check marketplace.yaml and every plugin, as the PR CI does
	$(MB) plugins validate --marketplace .

tags: ## List the tags the next release would create
	$(MB) plugins validate --marketplace . --print-tags

release: ## Build the binaries of every compiled plugin (plugins with a Makefile)
	@for mk in plugins/*/Makefile; do \
	  $(MAKE) --no-print-directory -C "$$(dirname "$$mk")" release || exit 1; \
	done

##@ Software plugin

catalog-hash: ## Print the sha256 of a download for the software catalog: make catalog-hash URL=<https-url>
	@$(MAKE) --no-print-directory -C plugins/software catalog-hash URL="$(URL)"

catalog-outdated: ## Compare the versions of the software catalog with the ones the vendors publish
	@$(MAKE) --no-print-directory -C plugins/software catalog-outdated

catalog-update: ## Move the outdated software of the catalog to the newest versions, or only one: make catalog-update [NAME=<software>]
	@$(MAKE) --no-print-directory -C plugins/software catalog-update NAME="$(NAME)"
