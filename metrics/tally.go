package metrics

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/paralin/modlock/internal/rules"
	metricspb "github.com/paralin/modlock/src/wasm/metrics"
)

// Tally keeps one player's totals of one mod's metrics.
type Tally struct {
	// totals holds each metric's total by name and label.
	totals map[key]float64
}

// key names one total.
type key struct {
	// name is the metric's name.
	name string
	// label is the label the values were added under, or empty.
	label string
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

// Totals returns the totals in name and label order, so one session reads the
// same way each time.
func (t *Tally) Totals() *metricspb.MetricTotals {
	// List the totals in order, then copy each into the message.
	keys := slices.SortedFunc(maps.Keys(t.totals), func(a, b key) int {
		return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.label, b.label))
	})
	totals := &metricspb.MetricTotals{}
	for _, k := range keys {
		totals.Totals = append(totals.Totals, &metricspb.MetricTotal{Name: k.name, Label: k.label, Value: t.totals[k]})
	}
	return totals
}

// Text describes the totals in one line, such as "hud.opened[compact] 3".
func (t *Tally) Text() string {
	var parts []string
	for _, total := range t.Totals().GetTotals() {
		name := total.GetName()
		if label := total.GetLabel(); label != "" {
			name += "[" + label + "]"
		}
		parts = append(parts, name+" "+rules.NumberText(total.GetValue()))
	}
	return strings.Join(parts, ", ")
}
