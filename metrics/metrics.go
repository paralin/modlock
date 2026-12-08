// Package metrics holds the rules for the metrics a mod declares in its
// manifest: which declarations a build may carry, which labels a call may
// name, and how each kind combines the values added to it.
package metrics

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/paralin/modlock/src/wasm"
	metricspb "github.com/paralin/modlock/src/wasm/metrics"
	"github.com/pkg/errors"
)

const (
	// limit bounds how many metrics a mod declares.
	limit = 32
	// labelLimit bounds the labels of one metric.
	labelLimit = 64
)

var (
	// namePattern matches a metric name.
	namePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]{0,63}$`)
	// labelPattern matches a metric label.
	labelPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,32}$`)
)

// Find returns the metric named name that manifest declares, or nil.
func Find(manifest *wasm.Manifest, name string) *metricspb.Metric {
	for _, metric := range manifest.GetMetrics() {
		if metric.GetName() == name {
			return metric
		}
	}
	return nil
}

// Labeled reports whether a call may label metric with label: one of its
// labels, or empty for a metric without labels.
func Labeled(metric *metricspb.Metric, label string) bool {
	labels := metric.GetLabels()
	if len(labels) == 0 {
		return label == ""
	}
	return slices.Contains(labels, label)
}

// Validate checks the metrics manifest declares.
func Validate(manifest *wasm.Manifest) error {
	// Bound the number of declarations.
	metrics := manifest.GetMetrics()
	if len(metrics) > limit {
		return errors.Errorf("mod.json declares more than %d metrics", limit)
	}

	// Check each declaration and reject repeated names.
	seen := make(map[string]struct{}, len(metrics))
	for _, metric := range metrics {
		if err := validate(metric); err != nil {
			return err
		}
		name := metric.GetName()
		if _, dup := seen[name]; dup {
			return errors.Errorf("mod.json declares metric %q twice", name)
		}
		seen[name] = struct{}{}
	}
	return nil
}

// validate checks one declared metric.
func validate(metric *metricspb.Metric) error {
	// Check the name the code adds to and how the metric combines values.
	name := metric.GetName()
	if !namePattern.MatchString(name) {
		return errors.Errorf("metric %q name must be up to 64 letters, digits, underscores and dots, starting with a letter or underscore", name)
	}
	switch metric.GetKind() {
	case metricspb.Metric_KIND_COUNT, metricspb.Metric_KIND_SUM, metricspb.Metric_KIND_MAX:
	default:
		return errors.Errorf("metric %q kind must be KIND_COUNT, KIND_SUM or KIND_MAX", name)
	}

	// Check the labels a call may name.
	labels := metric.GetLabels()
	if len(labels) > labelLimit {
		return errors.Errorf("metric %q lists more than %d labels", name, labelLimit)
	}
	seen := make(map[string]struct{}, len(labels))
	for _, label := range labels {
		if !labelPattern.MatchString(label) {
			return errors.Errorf("metric %q label %q must be a short word", name, label)
		}
		if _, dup := seen[label]; dup {
			return errors.Errorf("metric %q lists label %q twice", name, label)
		}
		seen[label] = struct{}{}
	}
	return nil
}

// Tally keeps one player's totals of one mod's metrics.
type Tally struct {
	totals map[key]float64
}

// key names one total.
type key struct {
	name, label string
}

// Add adds value to metric's total under label.
func (t *Tally) Add(metric *metricspb.Metric, label string, value float64) {
	// Look up the running total, creating the map on first use.
	if t.totals == nil {
		t.totals = map[key]float64{}
	}
	k := key{metric.GetName(), label}
	total, found := t.totals[k]

	// Combine value with the total by the metric's kind.
	switch metric.GetKind() {
	case metricspb.Metric_KIND_COUNT:
		total++
	case metricspb.Metric_KIND_SUM:
		total += value
	case metricspb.Metric_KIND_MAX:
		if !found || value > total {
			total = value
		}
	}
	t.totals[k] = total
}

// Totals returns the totals in name and label order.
func (t *Tally) Totals() *metricspb.MetricTotals {
	// List the totals in a stable order, so one session reads the same way
	// each time.
	keys := make([]key, 0, len(t.totals))
	for k := range t.totals {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b key) int {
		return cmp.Or(strings.Compare(a.name, b.name), strings.Compare(a.label, b.label))
	})

	// Copy each total into the message.
	totals := &metricspb.MetricTotals{}
	for _, k := range keys {
		totals.Totals = append(totals.Totals, &metricspb.MetricTotal{Name: k.name, Label: k.label, Value: t.totals[k]})
	}
	return totals
}

// Text describes the totals in one line, such as "hud.opened[compact] 3".
func (t *Tally) Text() string {
	var text strings.Builder
	for i, total := range t.Totals().GetTotals() {
		if i > 0 {
			text.WriteString(", ")
		}
		text.WriteString(total.GetName())
		if label := total.GetLabel(); label != "" {
			text.WriteString("[" + label + "]")
		}
		text.WriteString(" " + strconv.FormatFloat(total.GetValue(), 'g', -1, 64))
	}
	return text.String()
}
