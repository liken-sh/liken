package chordnet

import (
	"math"
	"testing"
)

func TestExpIsCloseToTheRealOne(t *testing.T) {
	t.Parallel()
	var worst float64
	for x := float32(0); x > -100; x -= 0.00917 {
		worst = max(worst, math.Abs(float64(exp(x))-math.Exp(float64(x))))
	}
	if worst > 1e-6 {
		t.Errorf("exp is off by %v, want less than a millionth", worst)
	}
}
