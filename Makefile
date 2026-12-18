.PHONY: install product-eval uninstall

install:
	./install.sh --local

product-eval:
	go test ./internal/cli -run 'Test(ProjectAddListUseRemoveAndSelectionPriority|RememberGetLinkAndQueryWorkflow|IngestOptionalDirectoryAndSingleFile)' -v

uninstall:
	./install.sh --uninstall
