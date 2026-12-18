package gr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/itchyny/gojq"
	"mvdan.cc/sh/v3/interp"
)

func init() {
	builtins["cat"] = builtinCat
	builtins["printf"] = builtinPrintf
	builtins["sort"] = builtinSort
	builtins["uniq"] = builtinUniq
	builtins["wc"] = builtinWC
	builtins["grep"] = builtinGrep
	builtins["sed"] = builtinSed
	builtins["jq"] = builtinJQ
	builtins["find"] = builtinFind
	builtins["sleep"] = builtinSleep
	builtins["tr"] = builtinTR
}

func readInputs(hc interp.HandlerContext, operands []string) ([]byte, error) {
	if len(operands) == 0 {
		return io.ReadAll(hc.Stdin)
	}
	var out bytes.Buffer
	for _, name := range operands {
		if name == "-" {
			if _, err := io.Copy(&out, hc.Stdin); err != nil {
				return nil, err
			}
			continue
		}
		if !filepath.IsAbs(name) {
			name = filepath.Join(hc.Dir, name)
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		out.Write(data)
	}
	return out.Bytes(), nil
}

func builtinCat(_ context.Context, hc interp.HandlerContext, args []string) error {
	data, err := readInputs(hc, args[1:])
	if err != nil {
		return err
	}
	_, err = hc.Stdout.Write(data)
	return err
}

func builtinPrintf(_ context.Context, hc interp.HandlerContext, args []string) error {
	if len(args) == 1 {
		return nil
	}
	format := strings.ReplaceAll(args[1], `\n`, "\n")
	format = strings.ReplaceAll(format, `\t`, "\t")
	format = strings.ReplaceAll(format, `\\`, `\`)
	values := make([]any, 0, len(args)-2)
	for _, arg := range args[2:] {
		if number, err := strconv.Atoi(arg); err == nil {
			values = append(values, number)
		} else {
			values = append(values, arg)
		}
	}
	if strings.Contains(format, "%*") && len(values) > 0 {
		width, ok := values[0].(int)
		if !ok {
			return errors.New("printf: width must be an integer")
		}
		format = strings.Replace(format, "%*", "%"+strconv.Itoa(width), 1)
		values = values[1:]
	}
	_, err := fmt.Fprintf(hc.Stdout, format, values...)
	return err
}

func builtinTR(_ context.Context, hc interp.HandlerContext, args []string) error {
	if len(args) != 3 {
		return errors.New("tr: expected two character sets")
	}
	data, err := io.ReadAll(hc.Stdin)
	if err != nil {
		return err
	}
	from, to := []rune(args[1]), []rune(args[2])
	if len(from) == 0 || len(to) == 0 {
		return errors.New("tr: empty character set")
	}
	mapped := strings.Map(func(r rune) rune {
		for i, candidate := range from {
			if r == candidate {
				return to[min(i, len(to)-1)]
			}
		}
		return r
	}, string(data))
	_, err = io.WriteString(hc.Stdout, mapped)
	return err
}

func builtinSort(_ context.Context, hc interp.HandlerContext, args []string) error {
	data, err := readInputs(hc, args[1:])
	if err != nil {
		return err
	}
	lines := lines(string(data))
	sort.Strings(lines)
	if len(lines) > 0 {
		_, err = io.WriteString(hc.Stdout, strings.Join(lines, "\n")+"\n")
	}
	return err
}

func builtinUniq(_ context.Context, hc interp.HandlerContext, args []string) error {
	count := len(args) > 1 && args[1] == "-c"
	operands := args[1:]
	if count {
		operands = operands[1:]
	}
	data, err := readInputs(hc, operands)
	if err != nil {
		return err
	}
	lines := lines(string(data))
	for i := 0; i < len(lines); {
		j := i + 1
		for j < len(lines) && lines[j] == lines[i] {
			j++
		}
		if count {
			fmt.Fprintf(hc.Stdout, "%7d %s\n", j-i, lines[i])
		} else {
			fmt.Fprintln(hc.Stdout, lines[i])
		}
		i = j
	}
	return nil
}

func builtinWC(_ context.Context, hc interp.HandlerContext, args []string) error {
	lineMode := len(args) > 1 && args[1] == "-l"
	operands := args[1:]
	if lineMode {
		operands = operands[1:]
	}
	data, err := readInputs(hc, operands)
	if err != nil {
		return err
	}
	if lineMode {
		fmt.Fprintf(hc.Stdout, "%d", bytes.Count(data, []byte{'\n'}))
		if len(operands) > 0 {
			fmt.Fprintf(hc.Stdout, " %s", operands[0])
		}
		fmt.Fprintln(hc.Stdout)
		return nil
	}
	fmt.Fprintf(hc.Stdout, "%d %d %d\n", bytes.Count(data, []byte{'\n'}), len(bytes.Fields(data)), len(data))
	return nil
}

func builtinGrep(_ context.Context, hc interp.HandlerContext, args []string) error {
	var patterns []string
	var operands []string
	for _, arg := range args[1:] {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		if len(patterns) == 0 {
			patterns = append(patterns, arg)
		} else {
			operands = append(operands, arg)
		}
	}
	if len(patterns) == 0 {
		return errors.New("grep: missing pattern")
	}
	re, err := regexp.Compile(patterns[0])
	if err != nil {
		return err
	}
	data, err := readInputs(hc, operands)
	if err != nil {
		return err
	}
	for _, line := range lines(string(data)) {
		if re.MatchString(line) {
			fmt.Fprintln(hc.Stdout, line)
		}
	}
	return nil
}

func builtinSed(_ context.Context, hc interp.HandlerContext, args []string) error {
	if len(args) < 2 {
		return errors.New("sed: missing expression")
	}
	expression := args[1]
	if !strings.HasPrefix(expression, "s") || len(expression) < 4 {
		return errors.New("sed: only s/pattern/replacement/ is supported")
	}
	parts := strings.Split(expression[1:], expression[1:2])
	if len(parts) < 3 {
		return errors.New("sed: malformed substitution")
	}
	re, err := regexp.Compile(parts[1])
	if err != nil {
		return err
	}
	global := strings.Contains(parts[2], "g")
	data, err := readInputs(hc, args[2:])
	if err != nil {
		return err
	}
	for _, line := range lines(string(data)) {
		if global {
			line = re.ReplaceAllString(line, parts[2])
		} else {
			loc := re.FindStringIndex(line)
			if loc != nil {
				line = line[:loc[0]] + re.ReplaceAllString(line[loc[0]:loc[1]], parts[1]) + line[loc[1]:]
			}
		}
		fmt.Fprintln(hc.Stdout, line)
	}
	return nil
}

func builtinJQ(_ context.Context, hc interp.HandlerContext, args []string) error {
	compact := len(args) > 1 && args[1] == "-c"
	operands := args[1:]
	if compact {
		operands = operands[1:]
	}
	if len(operands) == 0 {
		return errors.New("jq: missing filter")
	}
	query, err := gojq.Parse(operands[0])
	if err != nil {
		return err
	}
	data, err := readInputs(hc, operands[1:])
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	for {
		var input any
		if err := decoder.Decode(&input); err == io.EOF {
			break
		} else if err != nil {
			return err
		}
		iter := query.Run(input)
		for {
			value, ok := iter.Next()
			if !ok {
				break
			}
			if err, ok := value.(error); ok {
				return err
			}
			encoded, err := json.Marshal(value)
			if err != nil {
				return err
			}
			if !compact {
				encoded, err = json.MarshalIndent(value, "", "  ")
				if err != nil {
					return err
				}
			}
			fmt.Fprintln(hc.Stdout, string(encoded))
		}
	}
	return nil
}

func builtinFind(_ context.Context, hc interp.HandlerContext, args []string) error {
	if len(args) < 2 {
		return errors.New("find: missing path")
	}
	root := args[1]
	if !filepath.IsAbs(root) {
		root = filepath.Join(hc.Dir, root)
	}
	pattern := ""
	if len(args) >= 4 && args[2] == "-name" {
		pattern = args[3]
	}
	return filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if pattern != "" {
			matched, err := filepath.Match(pattern, entry.Name())
			if err != nil || !matched {
				return err
			}
		}
		rel, err := filepath.Rel(hc.Dir, path)
		if err != nil {
			return err
		}
		fmt.Fprintln(hc.Stdout, filepath.ToSlash(rel))
		return nil
	})
}

func builtinSleep(ctx context.Context, _ interp.HandlerContext, args []string) error {
	if len(args) != 2 {
		return errors.New("sleep: expected one duration")
	}
	seconds, err := strconv.ParseFloat(args[1], 64)
	if err != nil {
		return err
	}
	timer := time.NewTimer(time.Duration(seconds * float64(time.Second)))
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
