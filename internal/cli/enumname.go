package cli

import (
	"fmt"
	"strings"
)

// enumName is the name of an enum value as people and the configuration write
// it: in lower case, without the prefix of its type.
//
//declscope:shared // every text output names enum values with it
func enumName(v fmt.Stringer, prefix string) string {
	return strings.ToLower(strings.TrimPrefix(v.String(), prefix))
}

// enumList lists the names of enum values, or says "none".
//
//declscope:shared // summaries and capabilities list extensions and TLVs with it
func enumList[E fmt.Stringer](values []E, prefix string) string {
	if len(values) == 0 {
		return "none"
	}
	names := make([]string, len(values))
	for i, v := range values {
		names[i] = enumName(v, prefix)
	}
	return strings.Join(names, ", ")
}
