package config

import (
	"strings"
	"testing"
)

func TestStringFallsBackWhenUnsetOrEmpty(t *testing.T) {
	t.Setenv("GMP_TEST_STRING", "")
	if got := String("GMP_TEST_STRING", "default"); got != "default" {
		t.Errorf("empty = %q, want default", got)
	}
	t.Setenv("GMP_TEST_STRING", "value")
	if got := String("GMP_TEST_STRING", "default"); got != "value" {
		t.Errorf("set = %q, want value", got)
	}
}

func TestIntParsesAndNamesTheVariableOnError(t *testing.T) {
	t.Setenv("GMP_TEST_INT", "")
	if got, err := Int("GMP_TEST_INT", 8); err != nil || got != 8 {
		t.Errorf("empty = %d, %v; want 8, nil", got, err)
	}
	t.Setenv("GMP_TEST_INT", "12")
	if got, err := Int("GMP_TEST_INT", 8); err != nil || got != 12 {
		t.Errorf("set = %d, %v; want 12, nil", got, err)
	}
	t.Setenv("GMP_TEST_INT", "twelve")
	if _, err := Int("GMP_TEST_INT", 8); err == nil || !strings.Contains(err.Error(), "GMP_TEST_INT") {
		t.Errorf("invalid = %v; want an error naming the variable", err)
	}
}

func TestFloatParsesAndNamesTheVariableOnError(t *testing.T) {
	t.Setenv("GMP_TEST_FLOAT", "0.5")
	if got, err := Float("GMP_TEST_FLOAT", 0); err != nil || got != 0.5 {
		t.Errorf("set = %v, %v; want 0.5, nil", got, err)
	}
	t.Setenv("GMP_TEST_FLOAT", "fast")
	if _, err := Float("GMP_TEST_FLOAT", 0); err == nil || !strings.Contains(err.Error(), "GMP_TEST_FLOAT") {
		t.Errorf("invalid = %v; want an error naming the variable", err)
	}
}
