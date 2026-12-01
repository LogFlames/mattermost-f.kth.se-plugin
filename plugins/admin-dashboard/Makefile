PLUGIN_ID := se.fysiksektionen.mattermost.admin-dashboard
VERSION := 0.1.0
STAGING := dist/$(PLUGIN_ID)

.PHONY: dist

dist:
	mkdir -p $(STAGING)/webapp/dist
	cd ../../webapp && npm exec -- webpack --config webpack.admin-dashboard.config.js --mode=production
	cp dist/webapp/dist/main.js $(STAGING)/webapp/dist/main.js
	cp plugin.json $(STAGING)/plugin.json
	COPYFILE_DISABLE=1 tar -C dist -czf dist/$(PLUGIN_ID)-$(VERSION).tar.gz $(PLUGIN_ID)
