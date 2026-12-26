//declscope:shared // Start and openOTLP start the exporters by this table; GetCapabilities lists it

package daemon

import "github.com/Akkanbe/gotwamp/internal/config"

// exporter is one way gotwampd hands out its results.
type exporter struct {
	name string
	// enabled reports whether a configuration turns it on.
	enabled func(*config.Config) bool
}

var (
	prometheusExporter = exporter{"prometheus", func(c *config.Config) bool { return c.Daemon.Metrics.Listen != "" }}
	jsonlExporter      = exporter{"jsonl", func(c *config.Config) bool { return c.Export.JSONL.Enabled }}
	otlpExporter       = exporter{"otlp", func(c *config.Config) bool { return c.Export.OTLP.Enabled }}

	exporters = []exporter{prometheusExporter, jsonlExporter, otlpExporter}
)
