package config

import "testing"

func TestValidateColumnOutputType(t *testing.T) {
	for _, valid := range []int{1, 2, 3, 4, 7, 8, 10, 15} {
		cfg := &AppConfig{ColumnOutputType: valid}
		if err := validateColumnOutputType(cfg); err != nil {
			t.Errorf("expected output=%d to be valid, got error: %v", valid, err)
		}
	}

	for _, invalid := range []int{-1, 0, 16, 32} {
		cfg := &AppConfig{ColumnOutputType: invalid}
		if err := validateColumnOutputType(cfg); err == nil {
			t.Errorf("expected output=%d to be invalid, got nil", invalid)
		}
	}
}
