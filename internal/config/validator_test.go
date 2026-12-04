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

func TestValidateTiming_CourseInterval(t *testing.T) {
	base := AppConfig{
		Interval:               1,
		PrintPDFWaitSeconds:    5,
		PrintPDFTimeoutSeconds: 60,
	}
	for _, valid := range []int{0, 5, 60, 300} {
		cfg := base
		cfg.CourseInterval = valid
		if err := validateTiming(&cfg); err != nil {
			t.Errorf("expected course-interval=%d to be valid, got %v", valid, err)
		}
	}
	for _, invalid := range []int{-1, 301} {
		cfg := base
		cfg.CourseInterval = invalid
		if err := validateTiming(&cfg); err == nil {
			t.Errorf("expected course-interval=%d to be invalid, got nil", invalid)
		}
	}
}
