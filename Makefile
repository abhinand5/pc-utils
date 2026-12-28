TOOLS := $(notdir $(patsubst %/Makefile,%,$(wildcard tools/*/Makefile)))

.PHONY: list test build install uninstall

list:
	@printf '%s\n' $(TOOLS)

test:
	@set -e; for t in $(TOOLS); do echo "== $$t"; $(MAKE) --no-print-directory -C tools/$$t test; done

build install uninstall:
	@test -n "$(TOOL)" || { echo "usage: make $@ TOOL=<name>   ($(TOOLS))"; exit 1; }
	@$(MAKE) --no-print-directory -C tools/$(TOOL) $@
