package render

import "testing"

func TestShadowReferenceSizeKeepsProportions(t *testing.T) {
	tests := []struct {
		width, height         int
		wantWidth, wantHeight int
	}{
		{6000, 4000, 768, 512},
		{4000, 6000, 512, 768},
		{300, 200, 768, 512},
		{20000, 2000, 2048, 205},
		{1, 1, 512, 512},
	}
	for _, test := range tests {
		width, height := shadowReferenceSize(test.width, test.height)
		if width != test.wantWidth || height != test.wantHeight {
			t.Errorf("shadowReferenceSize(%d, %d) = %d, %d, want %d, %d",
				test.width, test.height, width, height, test.wantWidth, test.wantHeight)
		}
	}
}
