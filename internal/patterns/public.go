package patterns

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// publicProviders are the names, before the public suffix, of the large mailbox providers where
// anyone may open an address. It is not every one of them: it catches a rule written by mistake,
// and the human who writes the rules answers for the rest.
var publicProviders = map[string]bool{
	"126": true, "163": true, "aol": true, "fastmail": true, "gmail": true, "gmx": true,
	"googlemail": true, "hey": true, "hotmail": true, "icloud": true, "live": true, "mac": true,
	"mail": true, "me": true, "msn": true, "outlook": true, "pm": true, "proton": true,
	"protonmail": true, "qq": true, "rocketmail": true, "tuta": true, "tutamail": true,
	"tutanota": true, "web": true, "yahoo": true, "yandex": true, "ymail": true, "zoho": true,
	"zohomail": true,
}

// checkNoApproval refuses approval = none on a rule that covers addresses anyone may obtain: with
// one, whatever can write a request can send itself what it likes and no human sees it. One exact
// address is a person the writer of the rule chose, so it is taken.
func checkNoApproval(r rule) error {
	switch r.form {
	case formAny:
		return errors.New("approval = none does not go with a pattern for every address")
	case formExact:
		return nil
	case formDomain, formSubs, formPrefixed:
	}
	registered, err := publicsuffix.EffectiveTLDPlusOne(r.domain)
	if err != nil {
		return fmt.Errorf("approval = none needs a domain one party registered: %w", err)
	}
	if name, _, dotted := strings.Cut(registered, "."); dotted && publicProviders[name] {
		return fmt.Errorf("approval = none does not go with %s, where anyone may open a mailbox", r.domain)
	}
	return nil
}
