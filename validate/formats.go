package validate

import "github.com/ritwikmitra/go-weft/validate/internal/formats"

// String formats for generated checks: each accepts exactly what the
// protovalidate rule of the same name accepts (the implementations are
// protovalidate's own).

// IsEmail reports whether s is an email address as the HTML standard
// defines it (string.email).
func IsEmail(s string) bool { return formats.IsEmail(s) }

// IsHostname reports whether s is a hostname (string.hostname).
func IsHostname(s string) bool { return formats.IsHostname(s) }

// IsIP reports whether s is an IPv4 or IPv6 address (string.ip).
func IsIP(s string) bool { return formats.IsIP(s, 0) }

// IsIPv4 reports whether s is an IPv4 address (string.ipv4).
func IsIPv4(s string) bool { return formats.IsIP(s, 4) }

// IsIPv6 reports whether s is an IPv6 address (string.ipv6).
func IsIPv6(s string) bool { return formats.IsIP(s, 6) }

// IsAddress reports whether s is a hostname or an IP address
// (string.address).
func IsAddress(s string) bool { return formats.IsHostname(s) || formats.IsIP(s, 0) }

// IsURI reports whether s is an absolute URI, RFC 3986 (string.uri).
func IsURI(s string) bool { return formats.IsURI(s) }

// IsURIRef reports whether s is a URI or a relative reference
// (string.uri_ref).
func IsURIRef(s string) bool { return formats.IsURIRef(s) }

// IsHostAndPort reports whether s is a host (hostname, IPv4 or bracketed
// IPv6) and a port (string.host_and_port).
func IsHostAndPort(s string) bool { return formats.IsHostAndPort(s, true) }

// IsULID reports whether s is a ULID (string.ulid).
func IsULID(s string) bool { return formats.IsULID(s) }

// IsIPWithPrefixLen reports whether s is an IP address with a prefix
// length, host bits allowed (string.ip_with_prefixlen).
func IsIPWithPrefixLen(s string) bool { return formats.IsIPPrefix(s, 0, false) }

// IsIPv4WithPrefixLen is IsIPWithPrefixLen for IPv4 only.
func IsIPv4WithPrefixLen(s string) bool { return formats.IsIPPrefix(s, 4, false) }

// IsIPv6WithPrefixLen is IsIPWithPrefixLen for IPv6 only.
func IsIPv6WithPrefixLen(s string) bool { return formats.IsIPPrefix(s, 6, false) }

// IsIPPrefix reports whether s is an IP network prefix with its host bits
// zero (string.ip_prefix).
func IsIPPrefix(s string) bool { return formats.IsIPPrefix(s, 0, true) }

// IsIPv4Prefix is IsIPPrefix for IPv4 only.
func IsIPv4Prefix(s string) bool { return formats.IsIPPrefix(s, 4, true) }

// IsIPv6Prefix is IsIPPrefix for IPv6 only.
func IsIPv6Prefix(s string) bool { return formats.IsIPPrefix(s, 6, true) }

// IsHeaderName reports whether s is an HTTP header name
// (string.well_known_regex HTTP_HEADER_NAME): by RFC 7230 when strict,
// else only free of NUL, CR and LF.
func IsHeaderName(s string, strict bool) bool { return formats.IsHeaderName(s, strict) }

// IsHeaderValue reports whether s is an HTTP header value
// (string.well_known_regex HTTP_HEADER_VALUE), strict as for IsHeaderName.
func IsHeaderValue(s string, strict bool) bool { return formats.IsHeaderValue(s, strict) }
