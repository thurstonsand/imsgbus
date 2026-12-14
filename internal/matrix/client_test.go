package matrix

import "testing"

func TestDisplayAddressWritesNumbersOut(t *testing.T) {
	for address, want := range map[string]string{
		"+18598593641":       "+1 859-859-3641",
		"+442071838750":      "+44 20 7183 8750",
		"97790":              "97790",
		"dana.w@example.com": "dana.w@example.com",
	} {
		if got := displayAddress(address); got != want {
			t.Errorf("displayAddress(%q) = %q; want %q", address, got, want)
		}
	}
}

func TestStartAddressTakesNumbersAndEmails(t *testing.T) {
	for identifier, want := range map[string]string{
		"(770) 687-9014":      "+17706879014",
		"+44 20 7183 8750":    "+442071838750",
		" Dana.W@Example.com": "dana.w@example.com",
	} {
		if got, err := startAddress(identifier); err != nil || got != want {
			t.Errorf("startAddress(%q) = %q, %v; want %q", identifier, got, err, want)
		}
	}
	for _, identifier := range []string{"Dana", "97790", "@", "dana@", "Dana <dana@example.com>"} {
		if got, err := startAddress(identifier); err == nil {
			t.Errorf("startAddress(%q) = %q; want an error", identifier, got)
		}
	}
}
