package kotocore

import "testing"

func TestNormalizeSpeakerIDParity(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"S01", "s1"},
		{"s2", "s2"},
		{"SPEAKER_00", "s1"},
		{"SPEAKER_01", "s2"},
		{"speaker_2", "s2"},
		{"1", "s1"},
		{"2", "s2"},
		{"A", "s1"},
		{"B", "s2"},
		{"me", "me"},
		{"   ", ""},
	}
	for _, tc := range cases {
		if got := NormalizeSpeakerID(tc.in); got != tc.want {
			t.Fatalf("NormalizeSpeakerID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
