.PHONY: install product-eval uninstall

install:
	./install.sh --local

product-eval:
	go test ./internal/cli -run 'Test(SetupMakesProjectReady|ExplorationCLIIsBoundedAndProgressive|ProgressiveRenderersDoNotLoadConnectedContent)' -v

uninstall:
	./install.sh --uninstall
