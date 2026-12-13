.PHONY: build models

build:
	python3 scripts/update_models.py --allow-stale
	go build -trimpath -ldflags="-s -w" -o dist/ .

models:
	python3 scripts/update_models.py
