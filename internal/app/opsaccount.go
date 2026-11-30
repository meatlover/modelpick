package app

import (
	"encoding/json"
	"math"
	"path/filepath"
	"strings"

	"github.com/meatlover/modelpick/internal/core"
)

// accountField is one locator field of a vendor, with the words the page's
// form uses for it.
type accountField struct{ key, what string }

var vendorFields = map[string][]accountField{
	"claude":      {{"config_dir", "a config dir"}},
	"codex":       {{"codex_home", "a Codex home"}},
	"opencode-go": {{"key_file", "a key file"}, {"key_line", "a key line"}},
	// Copilot reads OpenCode's own login: the vendor is known, with no locator.
	"copilot": nil,
}

// opAccountAdd stores the vendor's locator fields as typed (a "~" path stays
// "~"); fields of other vendors are ignored.
func opAccountAdd(doc *core.Doc, a opArgs, _ OpEnv) error {
	_, taken := doc.Accounts[a.Name]
	if err := checkNew("account", a.Name, taken); err != nil {
		return err
	}
	fields, ok := vendorFields[a.Vendor]
	if !ok {
		return refuse("Unknown vendor %q", a.Vendor)
	}
	acct := core.DocAccount{Vendor: a.Vendor}
	// Both locator fields absent (not blank) is OpenCode's own login.
	if a.Vendor == "opencode-go" && a.Fields["key_file"] == nil && a.Fields["key_line"] == nil {
		fields = nil // OpenCode's own login: no locator
	}
	for _, f := range fields {
		if err := setAccountField(&acct, a.Name, f, a.Fields[f.key]); err != nil {
			return err
		}
	}
	if doc.Accounts == nil {
		doc.Accounts = map[string]core.DocAccount{}
	}
	doc.Accounts[a.Name] = acct
	return nil
}

func setAccountField(acct *core.DocAccount, name string, f accountField, v any) error {
	if v == nil || v == "" {
		return refuse("Account %s needs %s", name, f.what)
	}
	if f.key == "key_line" {
		n, ok := v.(float64)
		if !ok || n < 1 || n != math.Trunc(n) || n > math.MaxInt32 {
			return refuse("Account %s: key line must be a whole number, 1 or more", name)
		}
		acct.KeyLine = int(n)
		return nil
	}
	s, ok := v.(string)
	if !ok {
		return refuse("Account %s needs %s", name, f.what)
	}
	// The rule core.Parse applies, refused here in the form's words.
	if !filepath.IsAbs(s) && s != "~" && !strings.HasPrefix(s, "~/") {
		return refuse("Account %s: %s must be an absolute path or start with ~", name, strings.TrimPrefix(f.what, "a "))
	}
	switch f.key {
	case "config_dir":
		acct.ConfigDir = s
	case "codex_home":
		acct.CodexHome = s
	case "key_file":
		acct.KeyFile = s
	}
	return nil
}

// opAccountSet changes one field of an account that is not a locator.
// The only one is max_used: a number 0–100 sets the account's usage
// ceiling, null clears it.
func opAccountSet(doc *core.Doc, a opArgs, _ OpEnv) error {
	acct, ok := doc.Accounts[a.Name]
	if !ok {
		return refuse("Unknown account %s", a.Name)
	}
	if a.Field != "max_used" {
		return refuse("Account %s: unknown field %s", a.Name, a.Field)
	}
	text := rawText(a.Value)
	if text == "null" {
		acct.MaxUsed = nil
		doc.Accounts[a.Name] = acct
		return nil
	}
	var v float64
	if text == "" {
		text = "nothing"
	}
	if json.Unmarshal(a.Value, &v) != nil {
		return refuse("Account %s max used: %s is not a number", a.Name, text)
	}
	// The range core.Parse applies, refused here in the page's words.
	if v < 0 || v > 100 {
		return refuse("Account %s max used: %s is outside 0–100%%", a.Name, text)
	}
	acct.MaxUsed = &v
	doc.Accounts[a.Name] = acct
	return nil
}

// opAccountRemove refuses an account a choice still uses, naming the first.
// With a.WithChoices it removes every choice that uses the account, any
// profile left with no choice, and the account, in this one edit.
func opAccountRemove(doc *core.Doc, a opArgs, _ OpEnv) error {
	if _, ok := doc.Accounts[a.Name]; !ok {
		return refuse("Unknown account %s", a.Name)
	}
	if a.WithChoices {
		dropChoicesOf(doc, a.Name)
	}
	for _, p := range sortedNames(doc.Profiles) {
		for i, c := range doc.Profiles[p] {
			if c.Account == a.Name {
				return refuse("Account %s is used by %s", a.Name, describe(p, doc.Profiles[p], i))
			}
		}
	}
	delete(doc.Accounts, a.Name)
	return nil
}

// dropChoicesOf removes the choices that use account, and the profiles that
// had only such choices (a profile in the file keeps at least one choice).
// A group left with one member becomes a plain choice.
func dropChoicesOf(doc *core.Doc, account string) {
	for p, choices := range doc.Profiles {
		kept := choices[:0:0]
		for _, c := range choices {
			if c.Account != account {
				kept = append(kept, c)
			}
		}
		switch {
		case len(kept) == len(choices):
		case len(kept) == 0:
			delete(doc.Profiles, p)
		default:
			doc.Profiles[p] = normalizeGroups(kept)
		}
	}
}
