package links

import "testing"

func TestKeepOnlyKeepsLinksFoundInTheSources(t *testing.T) {
	sources := []string{"Paga en https://pagos.example/factura/1 hoy", "web: Shop.Example"}
	for text, want := range map[string]string{
		"Pay at HTTPS://PAGOS.EXAMPLE/factura/1.": "Pay at HTTPS://PAGOS.EXAMPLE/factura/1.",
		"Buy at shop.example, then rest":          "Buy at shop.example, then rest",
		"Pay at evil.example/pay now":             "Pay at [link removed] now",
		"See https://evil.example/x.":             "See [link removed].",
		"Open t.co/abc or bank.com.ve":            "Open [link removed] or [link removed]",
		"Viaje a EE.UU. el 10.30, p.ej. Node.js":  "Viaje a EE.UU. el 10.30, p.ej. Node.js",
		"Update to version 1.2.3":                 "Update to version 1.2.3",
	} {
		if got := Keep(text, sources); got != want {
			t.Errorf("%q became %q, want %q", text, got, want)
		}
	}
}
