package api

import "testing"

func TestFormatBinarySize(t *testing.T) {
	cases := []struct {
		bytes int64
		want  string
	}{
		{512 * 1024, "0.5 Mi"},
		{8122336 * 1024, "7.75 Gi"},
		{122344908 * 1024, "116.7 Gi"},
		{119017126410, "110.8 Gi"},
		{1024, "0.001 Mi"},
		{0, "0 Mi"},
	}
	for _, tc := range cases {
		if got := formatBinarySize(tc.bytes); got != tc.want {
			t.Errorf("formatBinarySize(%d) = %q, want %q", tc.bytes, got, tc.want)
		}
	}
}
