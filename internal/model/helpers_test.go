package model_test

import (
	"errors"
	"testing"

	"github.com/exiguus/fedimatch/internal/model"
)

func TestHandleErrorMessage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		handle string
		want   string
	}{
		{
			name:   "missing domain",
			handle: "alice",
			want:   "invalid fediverse handle: alice (expected @user@domain)",
		},
		{
			name:   "empty handle",
			handle: "",
			want:   "invalid fediverse handle:  (expected @user@domain)",
		},
		{
			name:   "too many parts",
			handle: "@a@b@c",
			want:   "invalid fediverse handle: @a@b@c (expected @user@domain)",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			handleErr := &model.HandleError{Handle: test.handle}
			if got := handleErr.Error(); got != test.want {
				t.Errorf("Error() = %q, want %q", got, test.want)
			}
		})
	}

	// ParseHandle failures carry a *HandleError with the same message.
	_, _, perr := model.ParseHandle("alice")
	var parseErr *model.HandleError
	if !errors.As(perr, &parseErr) {
		t.Fatalf("expected *HandleError, got %v", perr)
	}
	const wantParse = "invalid fediverse handle: alice (expected @user@domain)"
	if got := parseErr.Error(); got != wantParse {
		t.Errorf("Error() = %q, want %q", got, wantParse)
	}
}

func TestTagURL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		instance string
		tag      string
		want     string
	}{
		{
			name:     "plain tag",
			instance: "example.social",
			tag:      "golang",
			want:     "https://example.social/tags/golang",
		},
		{
			name:     "tag with dashes",
			instance: "mas.example",
			tag:      "open-source",
			want:     "https://mas.example/tags/open-source",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := model.TagURL(test.instance, test.tag); got != test.want {
				t.Errorf("TagURL(%q, %q) = %q, want %q", test.instance, test.tag, got, test.want)
			}
		})
	}
}
