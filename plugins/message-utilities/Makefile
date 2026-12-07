PLUGIN_ID := se.fysiksektionen.mattermost.message-utilities
VERSION := 0.1.0
STAGING := dist/$(PLUGIN_ID)

.PHONY: dist test

dist:
	mkdir -p $(STAGING)/server/dist $(STAGING)/webapp/dist
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -o $(STAGING)/server/dist/plugin-linux-amd64 ./server
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -o $(STAGING)/server/dist/plugin-linux-arm64 ./server
	GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -o $(STAGING)/server/dist/plugin-darwin-amd64 ./server
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -o $(STAGING)/server/dist/plugin-darwin-arm64 ./server
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -o $(STAGING)/server/dist/plugin-windows-amd64.exe ./server
	cd ../../webapp && npm exec -- webpack --config webpack.message-utilities.config.js --mode=production
	cp dist/webapp/dist/main.js $(STAGING)/webapp/dist/main.js
	cp plugin.json $(STAGING)/plugin.json
	COPYFILE_DISABLE=1 tar -C dist -czf dist/$(PLUGIN_ID)-$(VERSION).tar.gz $(PLUGIN_ID)/plugin.json $(PLUGIN_ID)/server $(PLUGIN_ID)/webapp

test:
	go test ./server
