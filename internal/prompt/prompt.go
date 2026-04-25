package prompt

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

var reader = bufio.NewReader(os.Stdin)

func readLine() (string, error) {
	line, err := reader.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func String(label, def string) (string, error) {
	if def != "" {
		fmt.Printf("%s [%s]: ", label, def)
	} else {
		fmt.Printf("%s: ", label)
	}
	v, err := readLine()
	if err != nil {
		return "", err
	}
	if v == "" {
		return def, nil
	}
	return v, nil
}

func Int(label string, def int) (int, error) {
	for {
		s, err := String(label, strconv.Itoa(def))
		if err != nil {
			return 0, err
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			fmt.Println("Enter a valid integer.")
			continue
		}
		return n, nil
	}
}

func Confirm(label string, def bool) (bool, error) {
	suffix := "[y/N]"
	if def {
		suffix = "[Y/n]"
	}
	fmt.Printf("%s %s: ", label, suffix)
	v, err := readLine()
	if err != nil {
		return false, err
	}
	v = strings.TrimSpace(strings.ToLower(v))
	if v == "" {
		return def, nil
	}
	return v == "y" || v == "yes", nil
}

func Choice(label string, options []string, defIdx int) (int, string, error) {
	fmt.Println()
	fmt.Println(label)
	for i, o := range options {
		fmt.Printf("  %2d) %s\n", i+1, o)
	}
	for {
		s, err := String("Choose", strconv.Itoa(defIdx+1))
		if err != nil {
			return 0, "", err
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > len(options) {
			fmt.Println("Invalid selection.")
			continue
		}
		return n - 1, options[n-1], nil
	}
}
