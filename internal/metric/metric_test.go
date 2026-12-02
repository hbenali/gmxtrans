package metric

import "testing"

func TestSanitize(t *testing.T) {
	for in, want := range map[string]string{"a.b c\n1": "a_b_c_1", "ok-1_x": "ok-1_x", "é": "_"} {
		if got := Sanitize(in); got != want {
			t.Errorf("Sanitize(%q)=%q want %q", in, got, want)
		}
	}
	if got := SanitizePath("java.lang x"); got != "java.lang_x" {
		t.Errorf("SanitizePath=%q", got)
	}
}
