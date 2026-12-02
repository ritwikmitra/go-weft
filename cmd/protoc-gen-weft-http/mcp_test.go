package main

import "testing"

func TestSnake(t *testing.T) {
	for in, want := range map[string]string{"SayHello": "say_hello", "GetHTTPRoute": "get_http_route", "Hello": "hello", "ListV2Items": "list_v2_items"} {
		if got := snake(in); got != want {
			t.Errorf("snake(%q) = %q, want %q", in, got, want)
		}
	}
}
