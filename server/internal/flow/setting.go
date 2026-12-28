package flow

import "maps"

// Setting says what is wrong with a value an admin sets for a parameter of a
// definition that is in order: "form" where it is none of the parameter's type,
// "range" where it is outside what the parameter takes, "" where it may be set.
// It is held to as the parameter's own default is. value is as JSON gives it.
func Setting(parameter M, value any) string {
	if value == nil {
		return "form"
	}
	p := maps.Clone(parameter)
	p["default"] = value
	c := &checker{}
	c.typed("", p)
	for _, x := range c.out {
		if x.Path == "/default" {
			return x.Code
		}
	}
	return ""
}
