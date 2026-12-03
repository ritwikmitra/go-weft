package validate

import "testing"

// The format helpers are protovalidate's own code; these cases check the
// wiring of each wrapper. scripts/validate-conformance.sh checks them
// against protovalidate's full suite.
func TestFormats(t *testing.T) {
	for name, tc := range map[string]struct {
		fn       func(string) bool
		ok, fail string
	}{
		"email":          {IsEmail, "ada@example.com", "ada@"},
		"hostname":       {IsHostname, "api.example.com", "-api.example.com"},
		"ip":             {IsIP, "::1", "1.2.3"},
		"ipv4":           {IsIPv4, "10.0.0.1", "::1"},
		"ipv6":           {IsIPv6, "fe80::1", "10.0.0.1"},
		"address":        {IsAddress, "10.0.0.1", "a b"},
		"uri":            {IsURI, "https://example.com/a?b#c", "/relative"},
		"uri_ref":        {IsURIRef, "/relative", "http://[::1"},
		"host_and_port":  {IsHostAndPort, "[::1]:8080", "example.com"},
		"ulid":           {IsULID, "01ARZ3NDEKTSV4RRFFQ69G5FAV", "81ARZ3NDEKTSV4RRFFQ69G5FAV"},
		"ip_with_prefix": {IsIPWithPrefixLen, "10.0.0.1/8", "10.0.0.1"},
		"ipv4_prefixlen": {IsIPv4WithPrefixLen, "10.0.0.1/8", "::1/64"},
		"ipv6_prefixlen": {IsIPv6WithPrefixLen, "fe80::1/64", "10.0.0.1/8"},
		"ip_prefix":      {IsIPPrefix, "10.0.0.0/8", "10.0.0.1/8"},
		"ipv4_prefix":    {IsIPv4Prefix, "10.0.0.0/8", "fe80::/64"},
		"ipv6_prefix":    {IsIPv6Prefix, "fe80::/64", "fe80::1/64"},
		"header_name":    {func(s string) bool { return IsHeaderName(s, true) }, "content-type", "bad name"},
		"header_value":   {func(s string) bool { return IsHeaderValue(s, true) }, "text/plain", "a\x01b"},
	} {
		if !tc.fn(tc.ok) || tc.fn(tc.fail) {
			t.Errorf("%s: %q -> %v, %q -> %v", name, tc.ok, tc.fn(tc.ok), tc.fail, tc.fn(tc.fail))
		}
	}
	if !IsHeaderName("bad name", false) {
		t.Error("a loose header name may contain spaces")
	}
}
