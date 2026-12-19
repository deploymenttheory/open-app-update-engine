# Shortcuts for scripts/dev.py, which is what CI runs.
PYTHON ?= python3

.DEFAULT_GOAL := help
.PHONY: help tools lint fmt generate build test vuln check

help:
	@$(PYTHON) scripts/dev.py --help

tools lint fmt generate build test vuln check:
	@$(PYTHON) scripts/dev.py $@
