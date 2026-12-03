package validate

// Helpers for generated checks. They match protovalidate's results.

// smallList is the length up to which Unique compares pairs instead of
// building a set, which avoids allocating for typical lists.
const smallList = 16

// Unique reports whether no two items of s are equal (==, so NaN differs
// from itself and 0 equals -0, as in protovalidate's repeated.unique).
func Unique[T comparable](s []T) bool {
	if len(s) <= smallList {
		for i := range s {
			for j := i + 1; j < len(s); j++ {
				if s[i] == s[j] {
					return false
				}
			}
		}
		return true
	}
	seen := make(map[T]struct{}, len(s))
	for _, v := range s {
		if _, dup := seen[v]; dup {
			return false
		}
		seen[v] = struct{}{}
	}
	return true
}

// UniqueBytes reports whether no two items of s hold the same bytes.
func UniqueBytes(s [][]byte) bool {
	strs := make([]string, len(s))
	for i, b := range s {
		strs[i] = string(b)
	}
	return Unique(strs)
}

// IsUUID reports whether s is a UUID in its 36-character hyphenated form,
// in either case (protovalidate's string.uuid).
func IsUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := range len(s) {
		switch i {
		case 8, 13, 18, 23:
			if s[i] != '-' {
				return false
			}
		default:
			if !isHex(s[i]) {
				return false
			}
		}
	}
	return true
}

// IsTUUID reports whether s is a UUID without hyphens: 32 hex digits
// (protovalidate's string.tuuid).
func IsTUUID(s string) bool {
	if len(s) != 32 {
		return false
	}
	for i := range len(s) {
		if !isHex(s[i]) {
			return false
		}
	}
	return true
}

func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}
