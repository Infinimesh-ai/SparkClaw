package consoleapi

import "testing"

func TestJingSiIsTheIssuedBackendType(t *testing.T) {
	if !ValidDeviceType(TypeJingSi) || RoleFor(TypeJingSi) != RoleDomainHost {
		t.Fatalf("jingsi must be an issuable domain_host type")
	}
	if ValidDeviceType(TypeSparkClaw) {
		t.Fatalf("the console must no longer issue sparkclaw backend credentials")
	}
	if RoleFor(TypeSparkClaw) != RoleDomainHost {
		t.Fatalf("a legacy sparkclaw host that already joined keeps domain_host")
	}
	for _, typ := range []string{TypeDesktop, TypePhone, TypeWatch, TypeService} {
		if IsHostType(typ) || RoleFor(typ) != RoleOwnerDevice {
			t.Fatalf("%s must stay an owner device", typ)
		}
	}
}
