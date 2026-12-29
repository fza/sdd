package cliapp_test

// answered is args with the text question's answer a tool that advances a
// session requires, lost when they carry none: these tests do not hold the
// texts asked about.
func answered(tool string, args map[string]any) map[string]any {
	switch tool {
	case "start_procedure", "next", "park", "abandon":
	default:
		return args
	}
	if _, ok := args["answer"]; ok {
		return args
	}
	out := make(map[string]any, len(args)+1)
	for k, v := range args {
		out[k] = v
	}
	out["answer"] = "lost"
	return out
}
