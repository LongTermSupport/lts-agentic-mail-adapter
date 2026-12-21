package ident_test

import (
	"testing"

	"github.com/LongTermSupport/lts-agentic-mail-adapter/internal/ident"
)

func TestTheAdapterNamesItselfForTheLogsAndTheMailRoomsAccounts(t *testing.T) {
	if got := ident.Name(); got != "mail-adapter" {
		t.Fatalf("Name() = %q, want %q", got, "mail-adapter")
	}
}
