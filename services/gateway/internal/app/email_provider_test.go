package app

import "testing"

// The capability table replaced provider-identity branches; this pins the
// behavior each provider had under those branches.
func TestEmailProviderCapabilitiesMatchTheFormerProviderBranches(t *testing.T) {
	for _, tc := range []struct {
		provider string
		want     EmailProviderCapabilities
	}{
		{EmailProviderQQMail, EmailProviderCapabilities{ReplySubjectPrefix: "回复：", MarksReadAfterPageIntake: true, DiscoveryReceivedAt: true, Legacy15BindingDigest: EmailLegacy15QQBindingDigest}},
		{EmailProviderOutlook, EmailProviderCapabilities{DiscoveryReceivedAt: true, SubMicrosecondReceivedAt: true, AccountAddressMayBeInternal: true}},
		{EmailProviderGmail, EmailProviderCapabilities{SentOriginalRead: true}},
		{"yahoo", EmailProviderCapabilities{}},
		{"", EmailProviderCapabilities{}},
	} {
		if got := EmailProviderCapabilitiesOf(tc.provider); got != tc.want {
			t.Errorf("%q capabilities = %+v, want %+v", tc.provider, got, tc.want)
		}
	}
	for id, name := range map[string]string{EmailProviderQQMail: "QQ Mail", EmailProviderOutlook: "Outlook", EmailProviderGmail: "Gmail", "yahoo": ""} {
		if got := EmailProviderDisplayName(id); got != name {
			t.Errorf("%q display name = %q, want %q", id, got, name)
		}
	}
	for _, id := range EmailProviderIDs() {
		if EmailProviderDisplayName(id) == "" {
			t.Errorf("registered provider %q has no definition", id)
		}
	}
}

func TestContactAddressOmitsAnInternalAccountAddress(t *testing.T) {
	for provider, want := range map[string]string{EmailProviderQQMail: "a@qq.com", EmailProviderGmail: "a@qq.com", EmailProviderOutlook: ""} {
		if got := (EmailMailbox{Provider: provider, Address: "a@qq.com"}).ContactAddress(); got != want {
			t.Errorf("%s contact address = %q, want %q", provider, got, want)
		}
	}
}
