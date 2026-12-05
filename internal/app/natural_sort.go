package app

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// compareNatural orders file names the way file managers do: letters ignore
// case and runs of digits compare by numeric value, so "IMG_9" comes before
// "IMG_10" and "a.jpg" before "B.jpg". Names that are still equal (for
// example "a.jpg" and "A.jpg") fall back to a byte comparison so the order is
// total and stable.
func compareNatural(left, right string) int {
	l, r := left, right
	for l != "" && r != "" {
		if isASCIIDigit(l[0]) && isASCIIDigit(r[0]) {
			leftDigits, leftRest := splitDigits(l)
			rightDigits, rightRest := splitDigits(r)
			if result := compareDigitRuns(leftDigits, rightDigits); result != 0 {
				return result
			}
			l, r = leftRest, rightRest
			continue
		}
		leftRune, leftSize := utf8.DecodeRuneInString(l)
		rightRune, rightSize := utf8.DecodeRuneInString(r)
		leftFolded, rightFolded := unicode.ToLower(leftRune), unicode.ToLower(rightRune)
		if leftFolded != rightFolded {
			if leftFolded < rightFolded {
				return -1
			}
			return 1
		}
		l, r = l[leftSize:], r[rightSize:]
	}
	switch {
	case len(l) < len(r):
		return -1
	case len(l) > len(r):
		return 1
	}
	return strings.Compare(left, right)
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func splitDigits(s string) (string, string) {
	end := 0
	for end < len(s) && isASCIIDigit(s[end]) {
		end++
	}
	return s[:end], s[end:]
}

// compareDigitRuns compares two digit runs by value without parsing them, so
// arbitrarily long numbers cannot overflow.
func compareDigitRuns(left, right string) int {
	trimmedLeft := strings.TrimLeft(left, "0")
	trimmedRight := strings.TrimLeft(right, "0")
	if len(trimmedLeft) != len(trimmedRight) {
		if len(trimmedLeft) < len(trimmedRight) {
			return -1
		}
		return 1
	}
	if result := strings.Compare(trimmedLeft, trimmedRight); result != 0 {
		return result
	}
	// Equal values: "7" before "007".
	if len(left) != len(right) {
		if len(left) < len(right) {
			return -1
		}
		return 1
	}
	return 0
}
