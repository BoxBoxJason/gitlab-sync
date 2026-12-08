//go:build e2e

package e2e

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/cucumber/godog"
)

// valueColumn is the column of a metric table holding the expected value.
const valueColumn = "value"

// errNoCollector is returned by the steps that need the OTLP collector.
var errNoCollector = errors.New(`the scenario needs the step "an OTLP collector"`)

func (s *steps) registerMetricSteps(scenario *godog.ScenarioContext) {
	scenario.Step(`^an OTLP collector$`, s.startCollector)
	scenario.Step(`^the OTLP collector cannot be reached$`, s.stopCollector)
	scenario.Step(`^the environment variable "([^"]+)" is "(.*)"$`, s.environmentVariable)

	scenario.Step(`^the collector received no metrics$`, s.noMetrics)
	scenario.Step(`^the collector received "([^"]+)"$`, s.receivedMetric)
	scenario.Step(`^the collector received no "([^"]+)"$`, s.receivedNoMetric)
	scenario.Step(`^the collector received "([^"]+)" with the value (\d+)$`, s.metricValue)
	scenario.Step(`^the collector received "([^"]+)":$`, s.metricTable)
	scenario.Step(`^the collector received "([^"]+)" for the ([a-z_.]+) "([^"]*)"$`, s.metricAttributeValues)
	scenario.Step(`^the collector received "([^"]+)" with the ([a-z_.]+) "([^"]*)"$`, s.metricWithAttribute)
	scenario.Step(`^the metrics have the resource attribute "([^"]+)" "(.*)"$`, s.resourceAttribute)
}

func (s *steps) startCollector() error {
	if s.w.collector == nil {
		s.w.collector = newCollector()
	}

	return nil
}

// stopCollector closes the collector: its URL no longer answers.
func (s *steps) stopCollector() error {
	if s.w.collector == nil {
		return errNoCollector
	}

	s.w.collector.close()

	return nil
}

func (s *steps) environmentVariable(name, value string) error {
	s.w.environ[name] = s.w.expand(value)

	return nil
}

// metrics returns what the collector received from the last run.
func (s *steps) metrics() (*received, error) {
	if s.w.collector == nil {
		return nil, errNoCollector
	}

	_, err := s.w.lastRun()
	if err != nil {
		return nil, err
	}

	return s.w.collector.snapshot()
}

func (s *steps) noMetrics() error {
	got, err := s.metrics()
	if err != nil {
		return err
	}

	if got.exports != 0 {
		return fmt.Errorf("the collector received metrics%s%s", got, s.w.describe())
	}

	return nil
}

func (s *steps) receivedMetric(metric string) error {
	got, err := s.metrics()
	if err != nil {
		return err
	}

	if len(got.of(metric)) == 0 {
		return fmt.Errorf("the collector received no %s%s%s", metric, got, s.w.describe())
	}

	return nil
}

func (s *steps) receivedNoMetric(metric string) error {
	got, err := s.metrics()
	if err != nil {
		return err
	}

	if len(got.of(metric)) != 0 {
		return fmt.Errorf("the collector received %s%s", metric, got)
	}

	return nil
}

// metricValue checks the sum of the values of every series of a metric.
func (s *steps) metricValue(metric string, want int) error {
	got, err := s.metrics()
	if err != nil {
		return err
	}

	matching := got.of(metric)
	if len(matching) == 0 {
		return fmt.Errorf("the collector received no %s%s%s", metric, got, s.w.describe())
	}

	var total float64
	for _, current := range matching {
		total += current.value
	}

	if total != float64(want) {
		return fmt.Errorf("%s = %g, want %d%s", metric, total, want, got)
	}

	return nil
}

// metricTable checks the values of a metric, summed by the attributes of the
// table columns (the last one is "value"). The table must list every
// combination received: one that is not listed fails the step.
func (s *steps) metricTable(metric string, table *godog.Table) error {
	expected, err := parseMetricTable(table)
	if err != nil {
		return err
	}

	columns, want := expected.columns, expected.want

	got, err := s.metrics()
	if err != nil {
		return err
	}

	matching := got.of(metric)
	if len(matching) == 0 {
		return fmt.Errorf("the collector received no %s%s%s", metric, got, s.w.describe())
	}

	sums := make(map[string]float64)

	for _, current := range matching {
		values := make([]string, len(columns))
		for index, column := range columns {
			values[index] = current.attributes[column]
		}

		sums[strings.Join(values, " | ")] += current.value
	}

	if !maps.Equal(sums, want) {
		return fmt.Errorf("%s by %s = %v, want %v%s%s", metric, strings.Join(columns, ", "), sums, want, got, s.w.describe())
	}

	return nil
}

// metricExpectation is a parsed metric table.
type metricExpectation struct {
	// want is the expected value of each combination of attribute values.
	want map[string]float64
	// columns are the attributes the values are summed by.
	columns []string
}

// parseMetricTable parses a metric table: attribute columns, then "value".
func parseMetricTable(table *godog.Table) (*metricExpectation, error) {
	if len(table.Rows) < 2 { //nolint:mnd // a header and at least one row
		return nil, errors.New("the table needs a header and at least one row")
	}

	header := cellValues(table, 0)
	if header[len(header)-1] != valueColumn {
		return nil, fmt.Errorf("the last column of the table must be %q", valueColumn)
	}

	columns := header[:len(header)-1]

	want := make(map[string]float64)

	for index := 1; index < len(table.Rows); index++ {
		cells := cellValues(table, index)
		if len(cells) != len(header) {
			return nil, fmt.Errorf("row %d has %d cells, want %d", index, len(cells), len(header))
		}

		value, err := strconv.ParseFloat(cells[len(cells)-1], 64)
		if err != nil {
			return nil, fmt.Errorf("parse the value %q: %w", cells[len(cells)-1], err)
		}

		want[strings.Join(cells[:len(cells)-1], " | ")] = value
	}

	return &metricExpectation{columns: columns, want: want}, nil
}

// metricAttributeValues checks the values an attribute takes across the series
// of a metric: exactly the listed ones.
func (s *steps) metricAttributeValues(metric, attribute, list string) error {
	got, err := s.metrics()
	if err != nil {
		return err
	}

	values := make(map[string]bool)

	for _, current := range got.of(metric) {
		if value, ok := current.attributes[attribute]; ok {
			values[value] = true
		}
	}

	have := slices.Sorted(maps.Keys(values))
	want := slices.Sorted(slices.Values(splitList(list, ",")))

	if !slices.Equal(have, want) {
		return fmt.Errorf("%s has the %s %v, want %v%s", metric, attribute, have, want, got)
	}

	return nil
}

// metricWithAttribute checks that a series of a metric has the attribute value.
func (s *steps) metricWithAttribute(metric, attribute, value string) error {
	got, err := s.metrics()
	if err != nil {
		return err
	}

	for _, current := range got.of(metric) {
		if current.attributes[attribute] == value {
			return nil
		}
	}

	return fmt.Errorf("no %s series has the %s %q%s", metric, attribute, value, got)
}

// resourceAttribute checks the resource of every export.
func (s *steps) resourceAttribute(name, value string) error {
	got, err := s.metrics()
	if err != nil {
		return err
	}

	if len(got.resources) == 0 {
		return fmt.Errorf("the collector received no metrics%s", s.w.describe())
	}

	want := s.w.expand(value)

	for _, resource := range got.resources {
		if resource[name] != want {
			return fmt.Errorf("the resource attribute %s = %q, want %q (resource: %v)", name, resource[name], want, resource)
		}
	}

	return nil
}

// cellValues returns the trimmed cells of a row of the table.
func cellValues(table *godog.Table, row int) []string {
	values := make([]string, len(table.Rows[row].Cells))
	for index, cell := range table.Rows[row].Cells {
		values[index] = strings.TrimSpace(cell.Value)
	}

	return values
}
