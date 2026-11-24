// Package prompt owns every interactive terminal question bin asks.
package prompt

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/aaronflorey/bin/pkg/spinner"
	"golang.org/x/term"
)

// ErrAborted reports that the user declined, cancelled, or closed input.
var ErrAborted = errors.New("command aborted")

var errInteractiveRequired = errors.New("interactive selection required")

type MultiSelectOption struct {
	Label string
	Value string
}

var stdin io.Reader = os.Stdin

// One buffered reader per input stream, so a buffered read cannot swallow
// the answer to the next question.
var (
	lineSource io.Reader
	lineReader *bufio.Reader
)

func readLine() (string, error) {
	if lineReader == nil || lineSource != stdin {
		lineSource = stdin
		lineReader = bufio.NewReader(stdin)
	}
	line, err := lineReader.ReadString('\n')
	if errors.Is(err, io.EOF) {
		return "", ErrAborted
	}
	if err != nil {
		return "", fmt.Errorf("read input: %w", err)
	}
	return strings.TrimSpace(line), nil
}

func IsInteractive() bool {
	f, ok := stdin.(*os.File)
	if !ok {
		return true
	}
	return term.IsTerminal(int(f.Fd()))
}

func printMenu(msg string, labels []string) {
	fmt.Printf("\n%s\n", msg)
	for i, label := range labels {
		fmt.Printf("\n [%d] %s", i+1, label)
	}
}

// Select asks the user to pick one of labels and returns its index. A single
// option is returned without asking.
func Select(msg string, labels []string) (int, error) {
	if len(labels) == 1 {
		return 0, nil
	}
	if !IsInteractive() {
		return 0, errInteractiveRequired
	}
	resume := spinner.Pause()
	defer resume()

	printMenu(msg, labels)
	for {
		fmt.Printf("\n Select an option: ")
		input, err := readLine()
		if err != nil {
			return 0, err
		}
		choice, err := strconv.Atoi(input)
		if err != nil || choice < 1 || choice > len(labels) {
			fmt.Printf("Invalid option")
			continue
		}
		return choice - 1, nil
	}
}

// SelectOrEnter asks the user to pick one of options or type another value.
// It asks even for a single option, because the answer may be a custom value.
func SelectOrEnter(msg string, options []string) (string, error) {
	if !IsInteractive() {
		return "", errInteractiveRequired
	}
	resume := spinner.Pause()
	defer resume()

	printMenu(msg, options)
	for {
		fmt.Printf("\n Select an option or type a custom value: ")
		input, err := readLine()
		if err != nil {
			return "", err
		}
		if input == "" {
			continue
		}
		choice, err := strconv.Atoi(input)
		if err != nil {
			return input, nil
		}
		if choice < 1 || choice > len(options) {
			fmt.Printf("Invalid option")
			continue
		}
		return options[choice-1], nil
	}
}

func SelectMultiple(msg string, options []MultiSelectOption) ([]string, error) {
	if len(options) == 0 {
		return nil, nil
	}
	if !IsInteractive() {
		return nil, errInteractiveRequired
	}

	resume := spinner.Pause()
	defer resume()

	fmt.Printf("\n%s\n\n", msg)
	for i, opt := range options {
		fmt.Printf("  [%d] %s\n", i+1, opt.Label)
	}
	fmt.Printf("\nEnter comma-separated numbers (e.g. 1,3,5) or 'all': ")

	input, err := readLine()
	if err != nil {
		return nil, err
	}
	input = strings.ToLower(input)
	if input == "" {
		return nil, ErrAborted
	}

	if input == "all" {
		result := make([]string, len(options))
		for i, opt := range options {
			result[i] = opt.Value
		}
		return result, nil
	}

	selected := []string{}
	seen := map[int]bool{}
	for part := range strings.SplitSeq(input, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		idx, err := strconv.Atoi(part)
		if err != nil || idx < 1 || idx > len(options) {
			return nil, fmt.Errorf("invalid selection: %s", part)
		}
		if seen[idx] {
			continue
		}
		seen[idx] = true
		selected = append(selected, options[idx-1].Value)
	}

	return selected, nil
}

// Confirm asks a yes/no question that defaults to yes.
func Confirm(message string) error {
	return confirm(message, true)
}

// ConfirmDefaultNo asks a yes/no question that defaults to no.
func ConfirmDefaultNo(message string) error {
	return confirm(message, false)
}

func confirm(message string, defaultYes bool) error {
	resume := spinner.Pause()
	defer resume()

	choice := "[y/N]"
	if defaultYes {
		choice = "[Y/n]"
	}
	fmt.Printf("\n%s %s ", message, choice)

	response, err := readLine()
	if err != nil {
		return err
	}
	switch strings.ToLower(response) {
	case "y", "yes":
		return nil
	case "":
		if defaultYes {
			return nil
		}
	}
	return ErrAborted
}
