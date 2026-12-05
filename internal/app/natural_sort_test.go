package app

import (
	"slices"
	"testing"
)

func TestCompareNaturalOrdersLikeFileManagers(t *testing.T) {
	names := []string{"IMG_10.jpg", "b.jpg", "IMG_9.jpg", "A.jpg", "img_2.jpg", "a.jpg", "IMG_009.jpg", "photo 100.png", "photo 20.png"}
	slices.SortFunc(names, compareNatural)
	want := []string{"A.jpg", "a.jpg", "b.jpg", "img_2.jpg", "IMG_9.jpg", "IMG_009.jpg", "IMG_10.jpg", "photo 20.png", "photo 100.png"}
	if !slices.Equal(names, want) {
		t.Fatalf("order = %q\nwant    %q", names, want)
	}
}

func TestCompareNaturalHandlesHugeNumbers(t *testing.T) {
	if compareNatural("x99999999999999999999999", "x100000000000000000000000") >= 0 {
		t.Fatal("long digit runs were not compared by value")
	}
}
