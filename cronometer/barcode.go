package cronometer

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// The lengths a product's code has: EAN-8 or UPC-E, UPC-A, EAN-13, GTIN-14.
const (
	codeShort   = 8
	codeUPC     = 12
	codeEAN     = 13
	codeGTIN    = 14
	checkWeight = 3
	decimal     = 10
)

// barcodes is product codes as Cronometer keeps them, their digits alone,
// each once. A code is of the family a shop's scanner reads, EAN, UPC and
// GTIN, with the spaces and the dashes it is printed with or without; its
// last digit is checked, so that a digit misread off a label is refused and
// not kept as a code that never scans.
func barcodes(given []string) ([]string, error) {
	codes := []string{}

	for _, raw := range given {
		// Whatever space a label, or what copied it, has between the digits.
		code := strings.Map(func(written rune) rune {
			if written == '-' || unicode.IsSpace(written) {
				return -1
			}

			return written
		}, raw)

		if !slices.Contains([]int{codeShort, codeUPC, codeEAN, codeGTIN}, len(code)) ||
			strings.Trim(code, "0123456789") != "" {
			return nil, fmt.Errorf("%w: barcode %q is not 8, 12, 13 or 14 digits", ErrArgument, raw)
		}

		if !checked(code) {
			return nil, fmt.Errorf("%w: barcode %q has the wrong last digit, which checks the others", ErrArgument, raw)
		}

		if !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}

	return codes, nil
}

// checked is whether a code's last digit is the one its other digits give.
func checked(code string) bool {
	body, last := code[:len(code)-1], int(code[len(code)-1]-'0')

	if check(body) == last {
		return true
	}

	// A code of eight digits that is no EAN-8 may be a UPC-E, whose last
	// digit checks the UPC-A it is short for. A UPC-E starts with 0 or 1.
	return len(code) == codeShort && (code[0] == '0' || code[0] == '1') && check(expanded(code)) == last
}

// check is the digit that checks those digits: from the right, they weigh
// three and one in turn.
func check(digits string) int {
	total := 0

	for i := range len(digits) {
		digit := int(digits[len(digits)-1-i] - '0')

		if i%2 == 0 {
			digit *= checkWeight
		}

		total += digit
	}

	return (decimal - total%decimal) % decimal
}

// expanded is the UPC-A a UPC-E is short for, without its last digit. The
// UPC-E's seventh digit says where its zeros go.
func expanded(code string) string {
	const (
		system = 0
		rule   = 6
	)

	digits := code[system+1 : rule+1]

	switch digits[rule-1] {
	case '0', '1', '2':
		return code[:system+1] + digits[0:2] + digits[5:6] + "0000" + digits[2:5]
	case '3':
		return code[:system+1] + digits[0:3] + "00000" + digits[3:5]
	case '4':
		return code[:system+1] + digits[0:4] + "00000" + digits[4:5]
	default:
		return code[:system+1] + digits[0:5] + "0000" + digits[5:6]
	}
}
