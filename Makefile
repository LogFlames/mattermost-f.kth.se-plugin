PLUGINS := statistics google-groups keycloak default-channels translator digest general moderation notifications fohseriet bot-settings admin-dashboard

.PHONY: all dist test test-ci check-style

all: check-style test dist

dist:
	@for plugin in $(PLUGINS); do $(MAKE) -C plugins/$$plugin dist || exit $$?; done

test:
	go test ./...
	npm test --prefix webapp -- --runInBand

test-ci:
	go test -race ./...
	npm run test-ci --prefix webapp

check-style:
	go vet ./...
	npm run lint --prefix webapp
	npm run check-types --prefix webapp
