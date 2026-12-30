package patterns

import (
	"slices"
	"testing"
)

// Unit D, task D2: the recipient patterns and the order a decision is made in. A pattern is read
// strictly (a malformed one refuses the whole list), `*` never crosses `@` except as the whole
// pattern, an exclude beats everything, and a send needs a human unless every matching allow says
// approval = none and there is at least one.

func mustParse(t *testing.T, rules ...Rule) Set {
	t.Helper()
	set, err := Parse(rules)
	if err != nil {
		t.Fatalf("Parse(%v): %v", rules, err)
	}
	return set
}

func allow(p string) Rule     { return Rule{Kind: Allow, Pattern: p} }
func allowNone(p string) Rule { return Rule{Kind: Allow, Pattern: p, ApprovalNone: true, PerDay: 5} }

func TestADailyLimitGoesWithApprovalNoneAndNothingElse(t *testing.T) {
	for name, r := range map[string]Rule{
		"no limit":                {Kind: Allow, Pattern: "a@example.org", ApprovalNone: true},
		"a negative one":          {Kind: Allow, Pattern: "a@example.org", ApprovalNone: true, PerDay: -1},
		"a limit on an allow":     {Kind: Allow, Pattern: "a@example.org", PerDay: 1},
		"a limit on an exclusion": {Kind: Exclude, Pattern: "a@example.org", PerDay: 1},
	} {
		if _, err := Parse([]Rule{r}); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	set, err := Parse([]Rule{
		allowNone("a@example.org"), allow("*@example.org"), allowNone("*@example.org"), allowNone("b@example.org"),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []Cap{{Pattern: "a@example.org", PerDay: 5}, {Pattern: "*@example.org", PerDay: 5}}
	if got := set.Caps("a@example.org"); !slices.Equal(got, want) {
		t.Errorf("caps %v, want %v", got, want)
	}
}
func exclude(p string) Rule { return Rule{Kind: Exclude, Pattern: p} }

func TestEachPatternFormMatchesWhatItNames(t *testing.T) {
	for name, tc := range map[string]struct {
		pattern, addr string
		match         bool
	}{
		"exact":                           {"a@example.org", "a@example.org", true},
		"exact, another local":            {"a@example.org", "b@example.org", false},
		"any local at a domain":           {"*@example.org", "anyone@example.org", true},
		"any local, another domain":       {"*@example.org", "anyone@other.org", false},
		"any local, a subdomain":          {"*@example.org", "anyone@mail.example.org", false},
		"any local at any subdomain":      {"*@*.example.org", "x@mail.example.org", true},
		"subdomain form, deeper":          {"*@*.example.org", "x@a.b.example.org", true},
		"subdomain form, the bare domain": {"*@*.example.org", "x@example.org", false},
		"subdomain form, a lookalike":     {"*@*.example.org", "x@evilexample.org", false},
		"prefix and star":                 {"info*@example.org", "info-sales@example.org", true},
		"prefix alone":                    {"info*@example.org", "info@example.org", true},
		"prefix, another start":           {"info*@example.org", "sales-info@example.org", false},
		"star never crosses at":           {"info*@example.org", "info@evil.org@example.org", false},
		"catch-all":                       {"*", "any@where.example", true},
	} {
		// An exclude, since every form may be one.
		got := mustParse(t, exclude(tc.pattern)).Decide(tc.addr) == Refuse
		if got != tc.match {
			t.Errorf("%s: %q against %q matched %v, want %v", name, tc.pattern, tc.addr, got, tc.match)
		}
	}
}

func TestAMalformedPatternRefusesTheWholeList(t *testing.T) {
	for name, p := range map[string]string{
		"empty":                "",
		"no at":                "example.org",
		"two ats":              "a@b@example.org",
		"star in the domain":   "a@ex*ample.org",
		"two stars in a local": "a*b*@example.org",
		"star not last":        "a*b@example.org",
		"upper case":           "A@example.org",
		"a space":              "a b@example.org",
		"a quoted local":       `"a"@example.org`,
		"empty domain":         "a@",
		"empty local":          "@example.org",
		"subdomain star only":  "a@*.example.org",
		"a bare double star":   "**",
		"a trailing dot":       "a@example.org.",
		"percent routing":      "a%other.example@example.org",
		"bang routing":         "other.example!a@example.org",
		"a percent prefix":     "a%*@example.org",
		"a leading space":      " a@example.org",
		"a trailing space":     "a@example.org ",
	} {
		if _, err := Parse([]Rule{allow("ok@example.org"), allow(p)}); err == nil {
			t.Errorf("%s: %q was accepted", name, p)
		}
	}
	if _, err := Parse([]Rule{{Kind: 99, Pattern: "a@example.org"}}); err == nil {
		t.Error("a rule of no kind was accepted")
	}
	if _, err := Parse([]Rule{{Kind: Exclude, Pattern: "a@example.org", ApprovalNone: true}}); err == nil {
		t.Error("an exclude carrying approval = none was accepted")
	}
}

func TestNoApprovalIsRefusedWhereAnyoneMayHoldAnAddress(t *testing.T) {
	for _, p := range []string{
		"*",
		"*@gmail.com", "info*@gmail.com", "*@googlemail.com", "*@outlook.com", "*@hotmail.co.uk", "*@yahoo.co.jp",
		"*@mail.yahoo.com", "*@icloud.com", "*@proton.me", "*@gmx.net",
		"*@*.co.uk", "*@*.gmail.com", "*@*.github.io",
	} {
		if _, err := Parse([]Rule{allowNone(p)}); err == nil {
			t.Errorf("%q with approval = none was accepted", p)
		}
		if _, err := Parse([]Rule{allow(p), exclude(p)}); err != nil {
			t.Errorf("%q with an approval, or as an exclude, was refused: %v", p, err)
		}
	}
	for _, p := range []string{"bob@gmail.com", "*@example.org", "*@*.example.org", "*@example.co.uk", "*@live.example.org"} {
		if _, err := Parse([]Rule{allowNone(p)}); err != nil {
			t.Errorf("%q with approval = none was refused: %v", p, err)
		}
	}
}

func TestAnExcludeBeatsAnAllowAndACatchAll(t *testing.T) {
	for name, tc := range map[string]struct {
		allow Rule
		other Decision
	}{
		"an allow with approval = none": {allowNone("*@example.org"), SendWithoutHuman},
		"a catch-all":                   {allow("*"), NeedHuman},
	} {
		set := mustParse(t, tc.allow, exclude("boss@example.org"))
		if got := set.Decide("boss@example.org"); got != Refuse {
			t.Errorf("%s: an excluded recipient decided %v, want Refuse", name, got)
		}
		if got := set.Decide("other@example.org"); got != tc.other {
			t.Errorf("%s: another recipient decided %v, want %v", name, got, tc.other)
		}
	}
}

func TestAPlusTagDoesNotEscapeAnExclude(t *testing.T) {
	set := mustParse(t, allowNone("*@example.org"), exclude("boss@example.org"))
	for _, addr := range []string{"boss+invoice@example.org", "boss+a+b@example.org"} {
		if got := set.Decide(addr); got != Refuse {
			t.Errorf("%s decided %v, want Refuse", addr, got)
		}
	}
	if got := set.Decide("bossy@example.org"); got != SendWithoutHuman {
		t.Errorf("bossy decided %v: the strip must not take a prefix", got)
	}
}

func TestAnAllowMatchesTheFullCanonicalStringOnly(t *testing.T) {
	set := mustParse(t, allowNone("a@example.org"))
	if got := set.Decide("a+tag@example.org"); got != NeedHuman {
		t.Errorf("a plus-tagged recipient decided %v, want NeedHuman: an allow does not strip a tag", got)
	}
}

func TestSendingWithoutAHumanNeedsEveryMatchingAllowToSayNoApproval(t *testing.T) {
	for name, tc := range map[string]struct {
		rules []Rule
		want  Decision
	}{
		"one allow, approval none":    {[]Rule{allowNone("a@example.org")}, SendWithoutHuman},
		"one allow, silent":           {[]Rule{allow("a@example.org")}, NeedHuman},
		"two allows, both none":       {[]Rule{allowNone("a@example.org"), allowNone("*@example.org")}, SendWithoutHuman},
		"conflicting allows":          {[]Rule{allowNone("a@example.org"), allow("*@example.org")}, NeedHuman},
		"a silent allow that misses":  {[]Rule{allowNone("a@example.org"), allow("*@other.org")}, SendWithoutHuman},
		"no matching allow":           {[]Rule{allowNone("b@example.org")}, NeedHuman},
		"the empty list":              {nil, NeedHuman},
		"only an exclude that misses": {[]Rule{exclude("b@example.org")}, NeedHuman},
	} {
		if got := mustParse(t, tc.rules...).Decide("a@example.org"); got != tc.want {
			t.Errorf("%s: decided %v, want %v", name, got, tc.want)
		}
	}
}

func TestADecisionHasAReadableName(t *testing.T) {
	for d, want := range map[Decision]string{Refuse: "refuse", NeedHuman: "need-human", SendWithoutHuman: "send"} {
		if d.String() != want {
			t.Errorf("%d is %q, want %q", int(d), d.String(), want)
		}
	}
}
