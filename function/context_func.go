package function

import "strings"

// contextFuncHelpersKey is the second key of the persisted context
// wrapper used when a script stores a function value: alongside the
// function's own source it carries the top-level function declarations
// of the defining script, so helpers the function closes over (locutus
// ports like strip_tags -> _phpCastString) survive the JSON context
// round-trip and are recompiled with it.
const contextFuncHelpersKey = "__noderun_context_func_helpers__"

// functionDeclSource describes one top-level `function name(...) {...}`
// declaration extracted from a function-node script.
type functionDeclSource struct {
	name string
	src  string
}

// topLevelDecls extracts every depth-0 declaration — `function`
// declarations plus `const`/`let`/`var` statements — from a script
// body, in source order. Stored context functions are recompiled
// inside an IIFE built from these sources, so const tables the
// function closes over (locutus ports like strtotime -> formats /
// resultProto / the re* patterns) survive the JSON round-trip too.
// Comments, strings, template literals and regex literals are skipped
// so braces inside them cannot corrupt the depth tracking.
func topLevelDecls(script string) []functionDeclSource {
	var out []functionDeclSource
	i, depth := 0, 0
	n := len(script)
	for i < n {
		c := script[i]
		switch {
		case c == '/' && i+1 < n && script[i+1] == '/':
			i = skipLineComment(script, i)
			continue
		case c == '/' && i+1 < n && script[i+1] == '*':
			i = skipBlockComment(script, i)
			continue
		case c == '"' || c == '\'' || c == '`':
			i = skipString(script, i)
			continue
		case c == '/' && regexAllowed(script, i):
			i = skipRegex(script, i)
			continue
		case c == '{':
			depth++
		case c == '}':
			depth--
		case depth == 0 && c == 'f' && strings.HasPrefix(script[i:], "function") && wordBoundary(script, i-1) && wordBoundary(script, i+8):
			if decl, next, ok := parseFuncDecl(script, i); ok {
				out = append(out, decl)
				i = next
				continue
			}
		case depth == 0 && (c == 'c' || c == 'l' || c == 'v'):
			consumed := false
			for _, kw := range []string{"const", "let", "var"} {
				if c == kw[0] && i+len(kw) < n && strings.HasPrefix(script[i:], kw) &&
					wordBoundary(script, i-1) && wordBoundary(script, i+len(kw)) &&
					strings.ContainsRune(" \t\n\r", rune(script[i+len(kw)])) {
					if decl, next, ok := parseVarDecl(script, i, kw); ok {
						out = append(out, decl)
						i = next
						consumed = true
					}
					break
				}
			}
			if consumed {
				continue
			}
		}
		i++
	}
	return out
}

// parseVarDecl reads `const|let|var name = expr` (single declarator)
// starting at the keyword and returns the full statement source plus
// the offset just past it. The expression scan is string/comment/
// regex aware and ends at a depth-0 ';' or an ASI-style newline that
// cannot continue the expression. Destructuring declarations and
// declarations without an initializer are captured verbatim up to the
// same terminator.
func parseVarDecl(script string, start int, kw string) (functionDeclSource, int, bool) {
	i := start + len(kw)
	for i < len(script) && (script[i] == ' ' || script[i] == '\t' || script[i] == '\n' || script[i] == '\r') {
		i++
	}
	// Identifier (destructuring "{" / "[" is not supported — bail).
	nameStart := i
	for i < len(script) && isIdentChar(script[i]) {
		i++
	}
	name := script[nameStart:i]
	if name == "" {
		return functionDeclSource{}, 0, false
	}
	for i < len(script) && (script[i] == ' ' || script[i] == '\t') {
		i++
	}
	if i < len(script) && script[i] == '=' {
		i++
	}
	// Scan the statement: track bracket depth; end at ';' at depth 0
	// or at a newline at depth 0 that is not a continuation point.
	exprStart := i
	depth := 0
	for i < len(script) {
		if next := skipNonCode(script, i); next != i {
			i = next
			continue
		}
		switch script[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case ';':
			if depth == 0 {
				return functionDeclSource{name: name, src: script[start : i+1]}, i + 1, true
			}
		case '\n':
			if depth == 0 && !varDeclContinues(script, exprStart, i) {
				return functionDeclSource{name: name, src: script[start:i]}, i, true
			}
		}
		i++
	}
	return functionDeclSource{name: name, src: script[start:exprStart]}, len(script), true
}

// varDeclContinues reports whether the newline at position nl continues
// the declaration expression (ASI would NOT terminate it): the
// expression so far ends with an operator/open bracket, or the next
// significant character is a member access, operator, or closer.
func varDeclContinues(script string, exprStart, nl int) bool {
	// Previous significant char before the newline.
	j := nl - 1
	for j >= exprStart && (script[j] == ' ' || script[j] == '\t' || script[j] == '\r') {
		j--
	}
	if j < exprStart {
		return false
	}
	if strings.ContainsRune("=+-*/%<>&|^!~?:,([{", rune(script[j])) {
		return true
	}
	// Next significant char after the newline.
	k := nl + 1
	for k < len(script) && (script[k] == ' ' || script[k] == '\t' || script[k] == '\r' || script[k] == '\n') {
		k++
	}
	if k >= len(script) {
		return false
	}
	c := script[k]
	if strings.ContainsRune(".,;:)]}+-*/%<>=!&|^~?", rune(c)) {
		return true
	}
	// A line starting with an identifier/keyword/literal ends the decl.
	return false
}

// parseFuncDecl reads `function [*] name ( params ) { body }` starting
// at the 'f' of "function" and returns the declaration source plus the
// offset just past it.
func parseFuncDecl(script string, start int) (functionDeclSource, int, bool) {
	i := start + len("function")
	for i < len(script) && (script[i] == ' ' || script[i] == '\t' || script[i] == '\n' || script[i] == '\r') {
		i++
	}
	if i < len(script) && script[i] == '*' {
		i++
	}
	for i < len(script) && (script[i] == ' ' || script[i] == '\t') {
		i++
	}
	nameStart := i
	for i < len(script) && isIdentChar(script[i]) {
		i++
	}
	name := script[nameStart:i]
	if name == "" {
		return functionDeclSource{}, 0, false
	}
	// Skip the parameter list (strings/comments/regex aware via the
	// generic skipper). skipNonCode returns i unchanged for ordinary
	// characters, so advance manually when it does not skip ahead.
	for i < len(script) && script[i] != '{' {
		if next := skipNonCode(script, i); next != i {
			i = next
		} else {
			i++
		}
	}
	if i >= len(script) {
		return functionDeclSource{}, 0, false
	}
	end := matchBrace(script, i)
	if end < 0 {
		return functionDeclSource{}, 0, false
	}
	return functionDeclSource{name: name, src: script[start : end+1]}, end + 1, true
}

// matchBrace returns the index of the '}' closing the '{' at start,
// skipping strings/comments/regex literals.
func matchBrace(script string, start int) int {
	depth := 0
	for i := start; i < len(script); {
		i = skipNonCode(script, i)
		if i >= len(script) {
			return -1
		}
		switch script[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return -1
}

// skipNonCode advances past comments/strings/regex at position i when
// one starts there; otherwise returns i unchanged.
func skipNonCode(script string, i int) int {
	if i >= len(script) {
		return i
	}
	c := script[i]
	if c == '/' && i+1 < len(script) && script[i+1] == '/' {
		return skipLineComment(script, i)
	}
	if c == '/' && i+1 < len(script) && script[i+1] == '*' {
		return skipBlockComment(script, i)
	}
	if c == '"' || c == '\'' || c == '`' {
		return skipString(script, i)
	}
	if c == '/' && regexAllowed(script, i) {
		return skipRegex(script, i)
	}
	return i
}

func skipLineComment(script string, i int) int {
	for i < len(script) && script[i] != '\n' {
		i++
	}
	return i
}

func skipBlockComment(script string, i int) int {
	end := strings.Index(script[i+2:], "*/")
	if end < 0 {
		return len(script)
	}
	return i + 2 + end + 2
}

func skipString(script string, i int) int {
	quote := script[i]
	i++
	for i < len(script) {
		if script[i] == '\\' {
			i += 2
			continue
		}
		if script[i] == quote {
			return i + 1
		}
		i++
	}
	return len(script)
}

func skipRegex(script string, i int) int {
	// i points at '/'; scan to the unescaped closing '/' then flags.
	i++
	inClass := false
	for i < len(script) {
		switch script[i] {
		case '\\':
			i += 2
			continue
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '/':
			if !inClass {
				i++
				for i < len(script) && isIdentChar(script[i]) {
					i++
				}
				return i
			}
		case '\n':
			return i // unterminated — treat as division
		}
		i++
	}
	return len(script)
}

// regexAllowed reports whether a '/' at position i can open a regex
// literal based on the previous significant character — the standard
// heuristic (after operators/openers/keywords, not after values).
func regexAllowed(script string, i int) bool {
	j := i - 1
	for j >= 0 && (script[j] == ' ' || script[j] == '\t' || script[j] == '\n' || script[j] == '\r') {
		j--
	}
	if j < 0 {
		return true
	}
	c := script[j]
	if strings.ContainsRune("=(:,[!&|?{};+-*%<>~^", rune(c)) {
		return true
	}
	// After identifiers/keywords like return/typeof/case, a '/' opens
	// a regex; after a value it is division.
	if isIdentChar(c) {
		k := j
		for k >= 0 && isIdentChar(script[k]) {
			k--
		}
		word := script[k+1 : j+1]
		switch word {
		case "return", "typeof", "case", "in", "of", "new", "delete", "void", "throw", "else", "do", "yield", "await", "instanceof":
			return true
		}
		return false
	}
	return false
}

func isIdentChar(c byte) bool {
	return c == '_' || c == '$' ||
		(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func wordBoundary(script string, i int) bool {
	return i < 0 || i >= len(script) || !isIdentChar(script[i])
}
