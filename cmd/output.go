package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"text/tabwriter"

	"gopkg.in/yaml.v3"
)

// isMachineReadable reports whether the selected --output format is meant for
// scripts rather than humans. Status chatter is suppressed for these.
func isMachineReadable() bool {
	switch outputFormat {
	case OutputFormatJSON, OutputFormatYAML, OutputFormatTable:
		return true
	default:
		return false
	}
}

// printStructured writes v using the selected machine-readable format.
func printStructured(v any) error {
	switch outputFormat {
	case OutputFormatYAML:
		data, err := yaml.Marshal(v)
		if err != nil {
			return fmt.Errorf("marshaling yaml: %w", err)
		}
		_, err = os.Stdout.Write(data)
		return err
	case OutputFormatTable:
		return printTable(v)
	default:
		data, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return fmt.Errorf("marshaling json: %w", err)
		}
		_, err = fmt.Fprintln(os.Stdout, string(data))
		return err
	}
}

var errNotTabular = errors.New("value cannot be rendered as a table")

// printTable renders v as an aligned table. Structs and slices of structs
// become column rows; a map renders whichever slice it holds as the table and
// prints its remaining keys as footers.
func printTable(v any) error {
	rv := derefValue(reflect.ValueOf(v))
	if !rv.IsValid() {
		return nil
	}

	if rv.Kind() == reflect.Map {
		return printTableMap(rv)
	}

	headers, rows, err := structTable(rv)
	if err != nil {
		return printTableKeyValue(rv)
	}
	return writeTable(headers, rows)
}

func printTableMap(rv reflect.Value) error {
	keys := rv.MapKeys()
	sort.Slice(keys, func(i, j int) bool { return fmt.Sprint(keys[i].Interface()) < fmt.Sprint(keys[j].Interface()) })

	var footers []string
	rendered := false
	for _, key := range keys {
		val := derefValue(rv.MapIndex(key))
		if !rendered && val.IsValid() {
			if headers, rows, err := structTable(val); err == nil {
				if err := writeTable(headers, rows); err != nil {
					return err
				}
				rendered = true
				continue
			}
		}
		footers = append(footers, fmt.Sprintf("%s: %s", key.Interface(), compactValue(val)))
	}

	if !rendered {
		rows := make([][]string, 0, len(keys))
		for i, key := range keys {
			rows = append(rows, []string{fmt.Sprint(key.Interface()), footers[i]})
		}
		return writeTable([]string{"KEY", "VALUE"}, rows)
	}

	for _, footer := range footers {
		fmt.Println(footer)
	}
	return nil
}

func printTableKeyValue(rv reflect.Value) error {
	if rv.Kind() != reflect.Struct {
		return writeTable([]string{"VALUE"}, [][]string{{compactValue(rv)}})
	}
	headers, values := structFields(rv)
	rows := make([][]string, 0, len(headers))
	for i, header := range headers {
		rows = append(rows, []string{header, values[i]})
	}
	return writeTable([]string{"FIELD", "VALUE"}, rows)
}

// structTable builds headers and rows for a struct or a slice/array of structs.
func structTable(rv reflect.Value) ([]string, [][]string, error) {
	switch rv.Kind() {
	case reflect.Struct:
		headers, values := structFields(rv)
		return headers, [][]string{values}, nil
	case reflect.Slice, reflect.Array:
		elem := rv.Type().Elem()
		for elem.Kind() == reflect.Pointer {
			elem = elem.Elem()
		}
		if elem.Kind() != reflect.Struct {
			return nil, nil, errNotTabular
		}
		headers, _ := structFields(reflect.New(elem).Elem())
		rows := make([][]string, 0, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			_, values := structFields(derefValue(rv.Index(i)))
			rows = append(rows, values)
		}
		return headers, rows, nil
	default:
		return nil, nil, errNotTabular
	}
}

// structFields returns the json field names of a struct and their rendered values.
func structFields(rv reflect.Value) ([]string, []string) {
	rt := rv.Type()
	headers := make([]string, 0, rt.NumField())
	values := make([]string, 0, rt.NumField())
	for i := 0; i < rt.NumField(); i++ {
		field := rt.Field(i)
		if field.PkgPath != "" {
			continue // unexported
		}
		name := field.Name
		if tag, ok := field.Tag.Lookup("json"); ok {
			tagName := strings.Split(tag, ",")[0]
			if tagName == "-" {
				continue
			}
			if tagName != "" {
				name = tagName
			}
		}
		headers = append(headers, name)
		values = append(values, compactValue(rv.Field(i)))
	}
	return headers, values
}

func writeTable(headers []string, rows [][]string) error {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(w, strings.Join(headers, "\t")); err != nil {
		return err
	}
	for _, row := range rows {
		if _, err := fmt.Fprintln(w, strings.Join(row, "\t")); err != nil {
			return err
		}
	}
	return w.Flush()
}

// compactValue renders a scalar directly and everything else as compact JSON.
func compactValue(rv reflect.Value) string {
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return ""
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Struct, reflect.Map, reflect.Slice, reflect.Array:
		data, err := json.Marshal(rv.Interface())
		if err != nil {
			return fmt.Sprint(rv.Interface())
		}
		return string(data)
	default:
		return fmt.Sprint(rv.Interface())
	}
}

func derefValue(rv reflect.Value) reflect.Value {
	for rv.IsValid() && (rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface) {
		if rv.IsNil() {
			return reflect.Value{}
		}
		rv = rv.Elem()
	}
	return rv
}
