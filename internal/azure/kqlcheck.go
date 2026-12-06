package azure

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"unicode"
)

// catalog is the committed Azure Monitor table schema.
type catalog struct {
	Source    string              `json:"source"`
	Retrieved string              `json:"retrieved"`
	Refresh   string              `json:"refresh"`
	Tables    map[string]tableDoc `json:"tables"`
}

type tableDoc struct {
	Source     string            `json:"source"`
	Learn      string            `json:"learn"`
	Attributes map[string]string `json:"attributes"`
	Columns    []columnDoc       `json:"columns"`
}

type columnDoc struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
}

func loadCatalog(path string) (catalog, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return catalog{}, err
	}
	var cat catalog
	if err := json.Unmarshal(b, &cat); err != nil {
		return catalog{}, err
	}
	if len(cat.Tables) == 0 {
		return catalog{}, fmt.Errorf("schema %s has no tables", path)
	}
	return cat, nil
}

// schemaProblems reports table and column names in kql that are not in cat.
// The scan is a tokenizer for the pipes Healbot ships (where, extend, project,
// take, join, union). It is not a KQL parser.
func schemaProblems(cat catalog, kql string) []string {
	tables, columns := queryRefs(kql)
	var problems []string
	for _, name := range tables {
		if _, ok := cat.Tables[name]; ok {
			continue
		}
		problems = append(problems, fmt.Sprintf("unknown table %q%s", name, hintTable(cat, name)))
	}
	seen := map[string]bool{}
	for _, name := range columns {
		if seen[name] {
			continue
		}
		seen[name] = true
		if columnKnown(cat, tables, name) {
			continue
		}
		problems = append(problems, fmt.Sprintf("unknown column %q%s", name, hintColumn(cat, tables, name)))
	}
	return problems
}

func columnKnown(cat catalog, tables []string, name string) bool {
	known := 0
	for _, table := range tables {
		doc, ok := cat.Tables[table]
		if !ok {
			continue
		}
		known++
		if hasColumn(doc, name) {
			return true
		}
	}
	if known > 0 {
		return false
	}
	for _, doc := range cat.Tables {
		if hasColumn(doc, name) {
			return true
		}
	}
	return false
}

func hasColumn(doc tableDoc, name string) bool {
	for _, col := range doc.Columns {
		if col.Name == name {
			return true
		}
	}
	return false
}

func hintTable(cat catalog, name string) string {
	if alt, ok := classicTables[strings.ToLower(name)]; ok {
		return " (workspace name is " + alt + ")"
	}
	for known := range cat.Tables {
		if strings.EqualFold(known, name) && known != name {
			return " (schema has " + known + ")"
		}
	}
	return ""
}

func hintColumn(cat catalog, tables []string, name string) string {
	if alt, ok := classicColumns[strings.ToLower(name)]; ok {
		return " (workspace name is " + alt + ")"
	}
	docs := make([]tableDoc, 0, len(tables))
	for _, table := range tables {
		if doc, ok := cat.Tables[table]; ok {
			docs = append(docs, doc)
		}
	}
	if len(docs) == 0 {
		for _, doc := range cat.Tables {
			docs = append(docs, doc)
		}
	}
	for _, doc := range docs {
		for _, col := range doc.Columns {
			if strings.EqualFold(col.Name, name) && col.Name != name {
				return " (schema has " + col.Name + ")"
			}
		}
	}
	return ""
}

// classicTables maps the Application Insights blade names to workspace tables.
var classicTables = map[string]string{
	"exceptions":          "AppExceptions",
	"requests":            "AppRequests",
	"dependencies":        "AppDependencies",
	"traces":              "AppTraces",
	"custommetrics":       "AppMetrics",
	"availabilityresults": "AppAvailabilityResults",
	"customevents":        "AppEvents",
	"pageviews":           "AppPageViews",
	"browsertimings":      "AppBrowserTimings",
}

// classicColumns maps the names that still work in the Application Insights
// Logs blade to the names a workspace query has to use.
var classicColumns = map[string]string{
	"timestamp":              "TimeGenerated",
	"problemid":              "ProblemId",
	"outermessage":           "OuterMessage",
	"outertype":              "OuterType",
	"outermethod":            "OuterMethod",
	"outerassembly":          "OuterAssembly",
	"innermostmessage":       "InnermostMessage",
	"innermosttype":          "InnermostType",
	"innermostmethod":        "InnermostMethod",
	"innermostassembly":      "InnermostAssembly",
	"operation_name":         "OperationName",
	"operation_id":           "OperationId",
	"customdimensions":       "Properties",
	"details":                "Details",
	"cloud_rolename":         "AppRoleName",
	"cloud_roleinstance":     "AppRoleInstance",
	"client_type":            "ClientType",
	"client_ip":              "ClientIP",
	"client_city":            "ClientCity",
	"client_stateorprovince": "ClientStateOrProvince",
	"client_countryorregion": "ClientCountryOrRegion",
	"client_browser":         "ClientBrowser",
	"client_os":              "ClientOS",
	"client_model":           "ClientModel",
	"session_id":             "SessionId",
	"user_id":                "UserId",
	"user_authenticatedid":   "UserAuthenticatedId",
	"user_accountid":         "UserAccountId",
	"sdkversion":             "SDKVersion",
	"severitylevel":          "SeverityLevel",
	"itemcount":              "ItemCount",
	"type":                   "ExceptionType",
}

func queryRefs(kql string) (tables, columns []string) {
	s := stripKQL(kql)
	extraTables, extraCols, s := peelSubqueries(s)
	tables = append(tables, extraTables...)
	columns = append(columns, extraCols...)
	defined := map[string]bool{}
	for i, pipe := range splitPipes(s) {
		op, rest := splitOp(pipe)
		switch op {
		case "":
			if i == 0 {
				if name := firstIdent(rest); name != "" && !isKeyword(name) {
					tables = append(tables, name)
				}
			}
		case "union":
			for _, name := range idents(rest) {
				if !isKeyword(name) && !defined[name] {
					tables = append(tables, name)
				}
			}
		case "join", "lookup":
			name := firstIdent(rest)
			if name != "" && !isKeyword(name) {
				tables = append(tables, name)
			}
			skipped := false
			for _, col := range columnRefs(rest, defined) {
				if !skipped && col == name {
					skipped = true
					continue
				}
				columns = append(columns, col)
			}
		case "where", "filter", "order", "sort", "distinct", "top", "mv-expand", "mv-apply":
			columns = append(columns, columnRefs(rest, defined)...)
		case "project", "project-away", "project-keep", "project-rename", "project-reorder", "extend", "summarize", "parse", "parse-where":
			aliases, cols := assignmentRefs(rest, defined)
			columns = append(columns, cols...)
			for _, alias := range aliases {
				defined[alias] = true
			}
		}
	}
	return tables, columns
}

func peelSubqueries(s string) (tables, columns []string, rest string) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '(' {
			b.WriteByte(s[i])
			continue
		}
		end := matchParen(s, i)
		if end < 0 {
			b.WriteByte(s[i])
			continue
		}
		inner := s[i+1 : end]
		if strings.Contains(inner, "|") {
			t, c := queryRefs(inner)
			tables = append(tables, t...)
			columns = append(columns, c...)
			b.WriteByte(' ')
			i = end
			continue
		}
		b.WriteString(s[i : end+1])
		i = end
	}
	return tables, columns, b.String()
}

func matchParen(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func assignmentRefs(expr string, defined map[string]bool) (aliases, cols []string) {
	for _, part := range splitComma(expr) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if name, rhs, ok := splitAssign(part); ok {
			aliases = append(aliases, name)
			cols = append(cols, columnRefs(rhs, defined)...)
			defined[name] = true
			continue
		}
		cols = append(cols, columnRefs(part, defined)...)
	}
	return aliases, cols
}

func splitAssign(part string) (name, rhs string, ok bool) {
	i := 0
	for i < len(part) && isSpace(part[i]) {
		i++
	}
	if i >= len(part) || !isIdentStart(part[i]) {
		return "", "", false
	}
	j := i + 1
	for j < len(part) && isIdentCont(part[j]) {
		j++
	}
	k := j
	for k < len(part) && isSpace(part[k]) {
		k++
	}
	if k >= len(part) || part[k] != '=' {
		return "", "", false
	}
	if k+1 < len(part) {
		switch part[k+1] {
		case '=', '~', '>':
			return "", "", false
		}
	}
	return part[i:j], strings.TrimSpace(part[k+1:]), true
}

func columnRefs(expr string, defined map[string]bool) []string {
	var out []string
	for i := 0; i < len(expr); {
		c := expr[i]
		if c == '$' {
			i++
			for i < len(expr) && isIdentCont(expr[i]) {
				i++
			}
			continue
		}
		if c >= '0' && c <= '9' {
			i = skipNumber(expr, i)
			continue
		}
		if !isIdentStart(c) {
			i++
			continue
		}
		j := i + 1
		for j < len(expr) && isIdentCont(expr[j]) {
			j++
		}
		tok := expr[i:j]
		i = j
		for i < len(expr) && expr[i] == '.' {
			k := i + 1
			if k < len(expr) && isIdentStart(expr[k]) {
				k++
				for k < len(expr) && isIdentCont(expr[k]) {
					k++
				}
				i = k
				continue
			}
			break
		}
		if isFuncCall(expr, i) || isKeyword(tok) || defined[tok] || isNumberOrDuration(tok) {
			continue
		}
		out = append(out, tok)
	}
	return out
}

func firstIdent(expr string) string {
	names := idents(expr)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

func idents(expr string) []string {
	var out []string
	for i := 0; i < len(expr); {
		if expr[i] == '$' {
			i++
			for i < len(expr) && isIdentCont(expr[i]) {
				i++
			}
			continue
		}
		if expr[i] >= '0' && expr[i] <= '9' {
			i = skipNumber(expr, i)
			continue
		}
		if !isIdentStart(expr[i]) {
			i++
			continue
		}
		j := i + 1
		for j < len(expr) && isIdentCont(expr[j]) {
			j++
		}
		tok := expr[i:j]
		i = j
		if isFuncCall(expr, i) || isKeyword(tok) {
			continue
		}
		out = append(out, tok)
	}
	return out
}

func isFuncCall(expr string, i int) bool {
	for i < len(expr) && isSpace(expr[i]) {
		i++
	}
	return i < len(expr) && expr[i] == '('
}

func skipNumber(expr string, i int) int {
	for i < len(expr) && ((expr[i] >= '0' && expr[i] <= '9') || expr[i] == '.') {
		i++
	}
	for i < len(expr) && isLetter(expr[i]) {
		i++
	}
	return i
}

func isNumberOrDuration(tok string) bool {
	if tok == "" {
		return false
	}
	i := 0
	sawDigit := false
	for i < len(tok) && ((tok[i] >= '0' && tok[i] <= '9') || tok[i] == '.') {
		if tok[i] >= '0' && tok[i] <= '9' {
			sawDigit = true
		}
		i++
	}
	if !sawDigit {
		return false
	}
	if i == len(tok) {
		return true
	}
	switch strings.ToLower(tok[i:]) {
	case "ms", "s", "m", "h", "d", "tick", "ticks":
		return true
	default:
		return false
	}
}

func splitPipes(s string) []string {
	var parts []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case '|':
			if depth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	return append(parts, s[start:])
}

func splitComma(s string) []string {
	var parts []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[':
			depth++
		case ')', ']':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	return append(parts, s[start:])
}

func splitOp(pipe string) (op, rest string) {
	pipe = strings.TrimSpace(pipe)
	if pipe == "" || !isIdentStart(pipe[0]) {
		return "", pipe
	}
	i := 1
	for i < len(pipe) && (isIdentCont(pipe[i]) || pipe[i] == '-') {
		i++
	}
	word := pipe[:i]
	if isOperator(word) {
		return strings.ToLower(word), strings.TrimSpace(pipe[i:])
	}
	return "", pipe
}

func stripKQL(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if strings.HasPrefix(s[i:], "//") {
			if j := strings.IndexByte(s[i:], '\n'); j >= 0 {
				i += j
				continue
			}
			break
		}
		if strings.HasPrefix(s[i:], "/*") {
			if j := strings.Index(s[i+2:], "*/"); j >= 0 {
				i += j + 3
				continue
			}
			break
		}
		if s[i] == '"' || s[i] == '\'' {
			q := s[i]
			i++
			for i < len(s) && s[i] != q {
				if s[i] == '\\' && i+1 < len(s) {
					i += 2
					continue
				}
				i++
			}
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isOperator(word string) bool {
	switch strings.ToLower(word) {
	case "where", "filter", "project", "project-away", "project-keep", "project-rename", "project-reorder",
		"extend", "summarize", "take", "limit", "top", "order", "sort", "distinct", "join", "union",
		"as", "parse", "parse-where", "mv-expand", "mv-apply", "evaluate", "render", "serialize",
		"scan", "search", "find", "lookup", "sample", "sample-distinct", "getschema", "invoke",
		"fork", "partition", "range", "print", "datatable", "facet", "make-series", "reduce",
		"top-nested", "top-hitters":
		return true
	default:
		return false
	}
}

func isKeyword(word string) bool {
	switch strings.ToLower(word) {
	case "where", "filter", "project", "extend", "summarize", "take", "limit", "top", "order", "sort",
		"distinct", "join", "union", "as", "parse", "evaluate", "render", "serialize", "scan",
		"search", "find", "lookup", "sample", "getschema", "invoke", "fork", "partition", "range",
		"print", "datatable", "facet", "reduce", "by", "asc", "desc", "on", "kind", "of", "with",
		"from", "to", "step", "and", "or", "not", "in", "has", "contains", "startswith", "endswith",
		"matches", "regex", "between", "true", "false", "null", "isfuzzy", "inner", "outer",
		"leftouter", "rightouter", "fullouter", "leftanti", "rightanti", "innerunique", "leftsemi",
		"rightsemi", "anti", "semi", "has_any", "has_all", "hint.strategy":
		return true
	default:
		return false
	}
}

func isIdentStart(c byte) bool {
	return c == '_' || isLetter(c)
}

func isIdentCont(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

func isLetter(c byte) bool {
	return unicode.IsLetter(rune(c))
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}
