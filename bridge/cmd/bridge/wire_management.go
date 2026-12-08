package main

import (
	"bbprinter/internal/api"
	"bbprinter/internal/printer"
)

// wirePrinterCheck builds the connection tester behind POST /api/v1/printer/check; nil without a pin store.
func wirePrinterCheck(d deps) api.PrinterChecker {
	if d.pins == nil {
		return nil
	}
	return printer.NewChecker(d.pins)
}
