package mapping

import "strconv"

func (m Mapper) channel(leaf, s string) bool {
	switch s {
	case "4.5":
		return true
	case "1.5", "2.5", "3.5", "5.5", "6.5":
		return leaf == "channel" && m.minor() >= 904
	}
	n, err := strconv.Atoi(s)
	if err != nil || strconv.Itoa(n) != s {
		return false
	}
	if n >= 0 && n <= 14 || n >= 17 && n <= 233 && (n-17)%4 == 0 {
		return true
	}
	switch n {
	case 16, 34, 36, 38, 40, 42, 44, 46, 48, 52, 56, 60, 64, 100, 104, 108, 112, 116, 120, 124, 128, 132, 136, 140, 144, 183, 184, 187, 188, 192, 196:
		return true
	case 15, 18, 19, 22, 23, 24, 26, 27, 28, 30, 31, 32, 35, 39, 43, 47, 50, 51, 55, 59:
		return m.minor() >= 1100
	}
	return false
}
