package config

import (
	"reflect"
	"slices"
)

// normalize gives a valid configuration one form for each meaning, so that
// Diff and the scheduler see only what changed: a key written with the value
// that it has without being written is no change.
//
//declscope:shared // Parse (config.go) ends with it
func (c *Config) normalize() {
	for i := range c.Sender.Sessions {
		s := &c.Sender.Sessions[i]
		if s.IPV == "" {
			s.IPV = "auto"
		}
		if s.Schedule.Type == "" {
			s.Schedule.Type = "periodic"
		}
	}
	unset := c.Reflector.Control
	unset.Modes = nil
	if slices.Equal(c.Reflector.Control.Modes, unset.OfferedModes()) {
		c.Reflector.Control.Modes = nil
	}
	dropEmpty(reflect.ValueOf(c).Elem())
}

// dropEmpty turns the empty lists and maps in v into nil ones.
func dropEmpty(v reflect.Value) {
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				dropEmpty(v.Field(i))
			}
		}
	case reflect.Slice:
		for i := range v.Len() {
			dropEmpty(v.Index(i))
		}
		fallthrough
	case reflect.Map:
		if v.Len() == 0 {
			v.SetZero()
		}
	}
}
