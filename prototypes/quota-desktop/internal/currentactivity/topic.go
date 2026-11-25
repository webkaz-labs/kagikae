package currentactivity

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/topic"
)

// topicRecords collects the opted-in model inputs from the same recent records.
type topicRecords struct {
	events      []topic.Event
	operations  []topic.Operation
	skipLocal   bool
	lunaEnabled bool
}

func (r *topicRecords) addOperation(kind string) {
	if len(r.operations) == topic.RecentEvents {
		copy(r.operations, r.operations[1:])
		r.operations = r.operations[:len(r.operations)-1]
	}
	r.operations = append(r.operations, topic.Operation{Kind: kind})
}

func (r *topicRecords) lunaOperations() []topic.Operation {
	if r == nil {
		return nil
	}
	for i := range r.operations {
		r.operations[i].ID = "action-" + strconv.Itoa(i+1)
	}
	return r.operations
}

func (r *topicRecords) add(kind, target string) {
	if len(r.events) == topic.RecentEvents {
		copy(r.events, r.events[1:])
		r.events = r.events[:len(r.events)-1]
	}
	label := target
	if label == "" {
		label = kind
	} else if label == kind {
		// Distinguish a verified relative file from an operation-only label.
		label = "./" + target
	}
	r.events = append(r.events, topic.Event{Kind: kind, Label: label})
}

func (r *topicRecords) input() topic.Input {
	if r == nil || len(r.events) == 0 {
		return topic.Input{}
	}
	for i := range r.events {
		r.events[i].ID = "action-" + strconv.Itoa(i+1)
	}
	return topic.Input{SchemaVersion: topic.SchemaVersion, Events: r.events}
}

func topicRequestTarget(payload map[string]any, name, root string) string {
	if root == "" || root == "/" || !strings.HasPrefix(root, "/") || path.Clean(root) != root ||
		strings.ContainsRune(root, '\\') || strings.IndexFunc(root, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
	}) >= 0 {
		return ""
	}
	var target string
	switch name {
	case "functions.read_file", "read_file":
		if payload["type"] != "function_call" {
			return ""
		}
		args, _ := payload["arguments"].(string)
		obj, err := strictObject([]byte(args))
		if err != nil {
			return ""
		}
		// Only the known single-file field names are allowed to specify a target.
		target, _ = obj["file_path"].(string)
		if value, ok := obj["path"]; ok {
			if _, ambiguous := obj["file_path"]; ambiguous {
				return ""
			}
			target, _ = value.(string)
		}
		for key := range obj {
			switch key {
			case "file_path", "path", "offset", "limit", "start_line", "end_line":
			default:
				return ""
			}
		}
	case "functions.apply_patch", "apply_patch":
		if payload["type"] != "custom_tool_call" {
			return ""
		}
		input, _ := payload["input"].(string)
		target = patchTarget(input)
	default:
		return ""
	}
	return relativeTopicTarget(root, target)
}

// patchTarget reads a single exact file header. A second header or move leaves
// the request ambiguous. Diff body lines are classified by prefix only.
func patchTarget(input string) string {
	begin, rest, ok := strings.Cut(input, "\n")
	if !ok || begin != "*** Begin Patch" {
		return ""
	}
	header, rest, ok := strings.Cut(rest, "\n")
	if !ok {
		return ""
	}
	target := ""
	for _, prefix := range [...]string{"*** Add File: ", "*** Update File: ", "*** Delete File: "} {
		if value, ok := strings.CutPrefix(header, prefix); ok {
			target = value
			break
		}
	}
	if target == "" {
		return ""
	}
	for rest != "" {
		var line string
		line, rest, _ = strings.Cut(rest, "\n")
		if line == "*** End Patch" {
			if rest == "" {
				return target
			}
			return ""
		}
		if line != "*** End of File" && !strings.HasPrefix(line, "@@") && !strings.HasPrefix(line, " ") &&
			!strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "-") {
			return ""
		}
	}
	return ""
}

var (
	normalizeTopicPathComponent = strings.NewReplacer("-", "", "_", "", ".", "")
	topicPathComponent          = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
)

func relativeTopicTarget(root, target string) string {
	if target == "" || path.Clean(target) != target {
		return ""
	}
	if strings.HasPrefix(target, "/") {
		var inside bool
		target, inside = strings.CutPrefix(target, root+"/")
		if !inside {
			return ""
		}
	}
	if len(target) > topic.MaxLabelRunes {
		return ""
	}
	for component := range strings.SplitSeq(target, "/") {
		if !topicPathComponent.MatchString(component) || strings.HasSuffix(component, ".") || credentialTopicComponent(component) {
			return ""
		}
	}
	// A patch header slice must not keep the decoded patch body alive.
	return strings.Clone(target)
}

func credentialTopicComponent(component string) bool {
	lower := strings.ToLower(component)
	switch path.Ext(lower) {
	case ".pem", ".key", ".ppk", ".p12", ".pfx", ".kdbx", ".jks", ".tfstate":
		return true
	}
	word := normalizeTopicPathComponent.Replace(lower)
	for _, blocked := range [...]string{
		"apikey", "authorization", "credential", "password", "passwd", "privatekey", "secret", "token",
		"htpasswd", "idrs", "iddsa", "ided25519", "idecdsa", "keychain", "knownhosts", "kubeconfig", "netrc",
		"authjson", "authconfig", "envlocal", "envproduction", "envstaging", "dockercfg",
	} {
		if strings.Contains(word, blocked) {
			return true
		}
	}
	return false
}
