package expr

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// ParseNumber parses a raw IoT scalar string into a float64.
// Supports decimals, scientific notation, hex (0x...), binary (0b...), octal (0o...),
// and common boolean strings (true/on -> 1, false/off -> 0).
func ParseNumber(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	lower := strings.ToLower(s)
	switch lower {
	case "true", "on":
		return 1, true
	case "false", "off":
		return 0, true
	}
	if strings.HasPrefix(lower, "0x") || strings.HasPrefix(lower, "-0x") || strings.HasPrefix(lower, "+0x") ||
		strings.HasPrefix(lower, "0b") || strings.HasPrefix(lower, "-0b") || strings.HasPrefix(lower, "+0b") ||
		strings.HasPrefix(lower, "0o") || strings.HasPrefix(lower, "-0o") || strings.HasPrefix(lower, "+0o") {
		if iv, err := strconv.ParseInt(s, 0, 64); err == nil {
			return float64(iv), true
		}
		if uv, err := strconv.ParseUint(s, 0, 64); err == nil {
			return float64(uv), true
		}
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		return f, true
	}
	return 0, false
}

// FormatResult formats a numeric evaluation result cleanly for display and string comparisons.
func FormatResult(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return ""
	}
	if math.Abs(v) < 1e15 && math.Abs(v-math.Round(v)) < 1e-9 {
		return strconv.FormatInt(int64(math.Round(v)), 10)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// Validate checks whether formula has valid syntax (empty formula is always valid).
func Validate(formula string) error {
	if strings.TrimSpace(formula) == "" {
		return nil
	}
	_, err := Compile(formula)
	return err
}

// Eval evaluates formula with variable x set to the given value.
func Eval(formula string, x float64) (float64, error) {
	prog, err := Compile(formula)
	if err != nil {
		return 0, err
	}
	return prog.Eval(x)
}

// Apply evaluates formula on a raw extracted scalar string.
// When formula is empty, raw is returned unchanged. When raw is non-numeric or evaluation fails, raw is returned.
func Apply(raw, formula string) string {
	f := strings.TrimSpace(formula)
	if f == "" {
		return raw
	}
	num, ok := ParseNumber(raw)
	if !ok {
		return raw
	}
	res, err := Eval(f, num)
	if err != nil {
		return raw
	}
	return FormatResult(res)
}

type tokKind int

const (
	tokEOF tokKind = iota
	tokNum
	tokIdent
	tokLParen
	tokRParen
	tokComma
	tokQMark
	tokColon
	tokPlus
	tokMinus
	tokMul
	tokDiv
	tokMod
	tokTilde
	tokBang
	tokAnd
	tokOr
	tokXor
	tokLShift
	tokRShift
	tokLogAnd
	tokLogOr
	tokEq
	tokNeq
	tokLt
	tokLe
	tokGt
	tokGe
)

type token struct {
	kind tokKind
	text string
	num  float64
}

func tokenize(src string) ([]token, error) {
	var out []token
	i := 0
	n := len(src)
	for i < n {
		c := src[i]
		if unicode.IsSpace(rune(c)) {
			i++
			continue
		}
		if c >= '0' && c <= '9' || (c == '.' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9') {
			start := i
			if c == '0' && i+1 < n && (src[i+1] == 'x' || src[i+1] == 'X' || src[i+1] == 'b' || src[i+1] == 'B' || src[i+1] == 'o' || src[i+1] == 'O') {
				i += 2
				for i < n && (isHexOrSep(src[i])) {
					i++
				}
				lit := strings.ReplaceAll(src[start:i], "_", "")
				iv, err := strconv.ParseInt(lit, 0, 64)
				if err != nil {
					uv, uerr := strconv.ParseUint(lit, 0, 64)
					if uerr != nil {
						return nil, fmt.Errorf("invalid integer literal %q", src[start:i])
					}
					out = append(out, token{kind: tokNum, num: float64(uv)})
				} else {
					out = append(out, token{kind: tokNum, num: float64(iv)})
				}
				continue
			}
			for i < n && ((src[i] >= '0' && src[i] <= '9') || src[i] == '.' || src[i] == '_') {
				i++
			}
			if i < n && (src[i] == 'e' || src[i] == 'E') {
				i++
				if i < n && (src[i] == '+' || src[i] == '-') {
					i++
				}
				for i < n && src[i] >= '0' && src[i] <= '9' {
					i++
				}
			}
			lit := strings.ReplaceAll(src[start:i], "_", "")
			v, err := strconv.ParseFloat(lit, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid number %q", src[start:i])
			}
			out = append(out, token{kind: tokNum, num: v})
			continue
		}

		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' {
			start := i
			for i < n && ((src[i] >= 'a' && src[i] <= 'z') || (src[i] >= 'A' && src[i] <= 'Z') || (src[i] >= '0' && src[i] <= '9') || src[i] == '_') {
				i++
			}
			out = append(out, token{kind: tokIdent, text: strings.ToLower(src[start:i])})
			continue
		}

		// Two-char operators
		if i+1 < n {
			two := src[i : i+2]
			var k tokKind
			switch two {
			case "<<":
				k = tokLShift
			case ">>":
				k = tokRShift
			case "&&":
				k = tokLogAnd
			case "||":
				k = tokLogOr
			case "==":
				k = tokEq
			case "!=":
				k = tokNeq
			case "<=":
				k = tokLe
			case ">=":
				k = tokGe
			}
			if k != tokEOF {
				out = append(out, token{kind: k, text: two})
				i += 2
				continue
			}
		}

		// Single-char operators
		var k tokKind
		switch c {
		case '(':
			k = tokLParen
		case ')':
			k = tokRParen
		case ',':
			k = tokComma
		case '?':
			k = tokQMark
		case ':':
			k = tokColon
		case '+':
			k = tokPlus
		case '-':
			k = tokMinus
		case '*':
			k = tokMul
		case '/':
			k = tokDiv
		case '%':
			k = tokMod
		case '~':
			k = tokTilde
		case '!':
			k = tokBang
		case '&':
			k = tokAnd
		case '|':
			k = tokOr
		case '^':
			k = tokXor
		case '<':
			k = tokLt
		case '>':
			k = tokGt
		default:
			return nil, fmt.Errorf("unexpected character %q at position %d", c, i)
		}
		out = append(out, token{kind: k, text: string(c)})
		i++
	}
	out = append(out, token{kind: tokEOF})
	return out, nil
}

func isHexOrSep(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F') || b == '_'
}

type node func(x float64) (float64, error)

// Program is a compiled numeric/bitwise expression ready for repeated evaluation.
type Program struct {
	root node
}

// Eval executes the compiled expression with variable x.
func (p *Program) Eval(x float64) (float64, error) {
	if p == nil || p.root == nil {
		return x, nil
	}
	v, err := p.root(x)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("invalid arithmetic result")
	}
	return v, nil
}

type parser struct {
	toks []token
	pos  int
}

func (p *parser) peek() token {
	if p.pos >= len(p.toks) {
		return token{kind: tokEOF}
	}
	return p.toks[p.pos]
}

func (p *parser) next() token {
	t := p.peek()
	if p.pos < len(p.toks) {
		p.pos++
	}
	return t
}

// Compile parses a formula string into an executable Program.
func Compile(src string) (*Program, error) {
	if strings.TrimSpace(src) == "" {
		return &Program{root: func(x float64) (float64, error) { return x, nil }}, nil
	}
	toks, err := tokenize(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	root, err := p.parseTernary()
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tokEOF {
		return nil, fmt.Errorf("unexpected token %q", p.peek().text)
	}
	return &Program{root: root}, nil
}

func (p *parser) parseTernary() (node, error) {
	cond, err := p.parseLogOr()
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tokQMark {
		return cond, nil
	}
	p.next()
	tBranch, err := p.parseTernary()
	if err != nil {
		return nil, err
	}
	if p.next().kind != tokColon {
		return nil, fmt.Errorf("expected ':' in ternary expression")
	}
	fBranch, err := p.parseTernary()
	if err != nil {
		return nil, err
	}
	return func(x float64) (float64, error) {
		c, err := cond(x)
		if err != nil {
			return 0, err
		}
		if c != 0 {
			return tBranch(x)
		}
		return fBranch(x)
	}, nil
}

func (p *parser) parseLogOr() (node, error) {
	left, err := p.parseLogAnd()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokLogOr {
		p.next()
		right, err := p.parseLogAnd()
		if err != nil {
			return nil, err
		}
		l, r := left, right
		left = func(x float64) (float64, error) {
			lv, err := l(x)
			if err != nil {
				return 0, err
			}
			if lv != 0 {
				return 1, nil
			}
			rv, err := r(x)
			if err != nil {
				return 0, err
			}
			if rv != 0 {
				return 1, nil
			}
			return 0, nil
		}
	}
	return left, nil
}

func (p *parser) parseLogAnd() (node, error) {
	left, err := p.parseBitOr()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokLogAnd {
		p.next()
		right, err := p.parseBitOr()
		if err != nil {
			return nil, err
		}
		l, r := left, right
		left = func(x float64) (float64, error) {
			lv, err := l(x)
			if err != nil {
				return 0, err
			}
			if lv == 0 {
				return 0, nil
			}
			rv, err := r(x)
			if err != nil {
				return 0, err
			}
			if rv != 0 {
				return 1, nil
			}
			return 0, nil
		}
	}
	return left, nil
}

func (p *parser) parseBitOr() (node, error) {
	left, err := p.parseBitXor()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokOr {
		p.next()
		right, err := p.parseBitXor()
		if err != nil {
			return nil, err
		}
		l, r := left, right
		left = func(x float64) (float64, error) {
			lv, err := l(x)
			if err != nil {
				return 0, err
			}
			rv, err := r(x)
			if err != nil {
				return 0, err
			}
			return float64(int64(lv) | int64(rv)), nil
		}
	}
	return left, nil
}

func (p *parser) parseBitXor() (node, error) {
	left, err := p.parseBitAnd()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokXor {
		p.next()
		right, err := p.parseBitAnd()
		if err != nil {
			return nil, err
		}
		l, r := left, right
		left = func(x float64) (float64, error) {
			lv, err := l(x)
			if err != nil {
				return 0, err
			}
			rv, err := r(x)
			if err != nil {
				return 0, err
			}
			return float64(int64(lv) ^ int64(rv)), nil
		}
	}
	return left, nil
}

func (p *parser) parseBitAnd() (node, error) {
	left, err := p.parseCmp()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokAnd {
		p.next()
		right, err := p.parseCmp()
		if err != nil {
			return nil, err
		}
		l, r := left, right
		left = func(x float64) (float64, error) {
			lv, err := l(x)
			if err != nil {
				return 0, err
			}
			rv, err := r(x)
			if err != nil {
				return 0, err
			}
			return float64(int64(lv) & int64(rv)), nil
		}
	}
	return left, nil
}

func (p *parser) parseCmp() (node, error) {
	left, err := p.parseShift()
	if err != nil {
		return nil, err
	}
	for {
		k := p.peek().kind
		if k != tokEq && k != tokNeq && k != tokLt && k != tokLe && k != tokGt && k != tokGe {
			break
		}
		p.next()
		right, err := p.parseShift()
		if err != nil {
			return nil, err
		}
		l, r := left, right
		op := k
		left = func(x float64) (float64, error) {
			lv, err := l(x)
			if err != nil {
				return 0, err
			}
			rv, err := r(x)
			if err != nil {
				return 0, err
			}
			var res bool
			switch op {
			case tokEq:
				res = lv == rv
			case tokNeq:
				res = lv != rv
			case tokLt:
				res = lv < rv
			case tokLe:
				res = lv <= rv
			case tokGt:
				res = lv > rv
			case tokGe:
				res = lv >= rv
			}
			if res {
				return 1, nil
			}
			return 0, nil
		}
	}
	return left, nil
}

func (p *parser) parseShift() (node, error) {
	left, err := p.parseAdd()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokLShift || p.peek().kind == tokRShift {
		op := p.next().kind
		right, err := p.parseAdd()
		if err != nil {
			return nil, err
		}
		l, r := left, right
		left = func(x float64) (float64, error) {
			lv, err := l(x)
			if err != nil {
				return 0, err
			}
			rv, err := r(x)
			if err != nil {
				return 0, err
			}
			sh := int(rv)
			if sh < 0 {
				sh = 0
			} else if sh > 63 {
				sh = 63
			}
			if op == tokLShift {
				return float64(int64(lv) << sh), nil
			}
			return float64(int64(lv) >> sh), nil
		}
	}
	return left, nil
}

func (p *parser) parseAdd() (node, error) {
	left, err := p.parseMul()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokPlus || p.peek().kind == tokMinus {
		op := p.next().kind
		right, err := p.parseMul()
		if err != nil {
			return nil, err
		}
		l, r := left, right
		left = func(x float64) (float64, error) {
			lv, err := l(x)
			if err != nil {
				return 0, err
			}
			rv, err := r(x)
			if err != nil {
				return 0, err
			}
			if op == tokPlus {
				return lv + rv, nil
			}
			return lv - rv, nil
		}
	}
	return left, nil
}

func (p *parser) parseMul() (node, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokMul || p.peek().kind == tokDiv || p.peek().kind == tokMod {
		op := p.next().kind
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		l, r := left, right
		left = func(x float64) (float64, error) {
			lv, err := l(x)
			if err != nil {
				return 0, err
			}
			rv, err := r(x)
			if err != nil {
				return 0, err
			}
			switch op {
			case tokMul:
				return lv * rv, nil
			case tokDiv:
				if rv == 0 {
					return 0, fmt.Errorf("division by zero")
				}
				return lv / rv, nil
			default:
				ri := int64(rv)
				if ri == 0 {
					return 0, fmt.Errorf("modulo by zero")
				}
				return float64(int64(lv) % ri), nil
			}
		}
	}
	return left, nil
}

func (p *parser) parseUnary() (node, error) {
	switch p.peek().kind {
	case tokPlus:
		p.next()
		return p.parseUnary()
	case tokMinus:
		p.next()
		sub, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return func(x float64) (float64, error) {
			v, err := sub(x)
			return -v, err
		}, nil
	case tokTilde:
		p.next()
		sub, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return func(x float64) (float64, error) {
			v, err := sub(x)
			return float64(^int64(v)), err
		}, nil
	case tokBang:
		p.next()
		sub, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return func(x float64) (float64, error) {
			v, err := sub(x)
			if err != nil {
				return 0, err
			}
			if v == 0 {
				return 1, nil
			}
			return 0, nil
		}, nil
	default:
		return p.parsePrimary()
	}
}

func (p *parser) parsePrimary() (node, error) {
	t := p.next()
	switch t.kind {
	case tokNum:
		v := t.num
		return func(float64) (float64, error) { return v, nil }, nil
	case tokLParen:
		inner, err := p.parseTernary()
		if err != nil {
			return nil, err
		}
		if p.next().kind != tokRParen {
			return nil, fmt.Errorf("expected ')'")
		}
		return inner, nil
	case tokIdent:
		if p.peek().kind == tokLParen {
			p.next()
			var args []node
			if p.peek().kind != tokRParen {
				for {
					arg, err := p.parseTernary()
					if err != nil {
						return nil, err
					}
					args = append(args, arg)
					if p.peek().kind == tokComma {
						p.next()
						continue
					}
					break
				}
			}
			if p.next().kind != tokRParen {
				return nil, fmt.Errorf("expected ')' after arguments to %s()", t.text)
			}
			return buildFuncCall(t.text, args)
		}
		switch t.text {
		case "x", "val", "value":
			return func(x float64) (float64, error) { return x, nil }, nil
		case "pi":
			return func(float64) (float64, error) { return math.Pi, nil }, nil
		default:
			return nil, fmt.Errorf("unknown identifier %q (use x for input value)", t.text)
		}
	default:
		return nil, fmt.Errorf("unexpected token %q", t.text)
	}
}

func buildFuncCall(name string, args []node) (node, error) {
	checkN := func(want int) error {
		if len(args) != want {
			return fmt.Errorf("%s() expects %d argument(s), got %d", name, want, len(args))
		}
		return nil
	}

	switch name {
	case "bit":
		if err := checkN(2); err != nil {
			return nil, err
		}
		return func(x float64) (float64, error) {
			v, err := args[0](x)
			if err != nil {
				return 0, err
			}
			pos, err := args[1](x)
			if err != nil {
				return 0, err
			}
			bitPos := int(pos)
			if bitPos < 0 || bitPos > 62 {
				return 0, nil
			}
			return float64((int64(v) >> bitPos) & 1), nil
		}, nil

	case "bits":
		if err := checkN(3); err != nil {
			return nil, err
		}
		return func(x float64) (float64, error) {
			v, err := args[0](x)
			if err != nil {
				return 0, err
			}
			off, err := args[1](x)
			if err != nil {
				return 0, err
			}
			w, err := args[2](x)
			if err != nil {
				return 0, err
			}
			shift := int(off)
			width := int(w)
			if shift < 0 {
				shift = 0
			} else if shift > 62 {
				shift = 62
			}
			if width <= 0 {
				return 0, nil
			}
			if width >= 63 {
				width = 62
			}
			mask := int64((uint64(1) << width) - 1)
			return float64((int64(v) >> shift) & mask), nil
		}, nil

	case "byte":
		if err := checkN(2); err != nil {
			return nil, err
		}
		return func(x float64) (float64, error) {
			v, err := args[0](x)
			if err != nil {
				return 0, err
			}
			idx, err := args[1](x)
			if err != nil {
				return 0, err
			}
			bi := int(idx)
			if bi < 0 || bi > 7 {
				return 0, nil
			}
			return float64((uint64(int64(v)) >> (bi * 8)) & 0xFF), nil
		}, nil

	case "u8":
		if err := checkN(1); err != nil {
			return nil, err
		}
		return func(x float64) (float64, error) {
			v, err := args[0](x)
			return float64(uint8(int64(v))), err
		}, nil

	case "s8":
		if err := checkN(1); err != nil {
			return nil, err
		}
		return func(x float64) (float64, error) {
			v, err := args[0](x)
			return float64(int8(uint8(int64(v)))), err
		}, nil

	case "u16":
		if err := checkN(1); err != nil {
			return nil, err
		}
		return func(x float64) (float64, error) {
			v, err := args[0](x)
			return float64(uint16(int64(v))), err
		}, nil

	case "s16":
		if err := checkN(1); err != nil {
			return nil, err
		}
		return func(x float64) (float64, error) {
			v, err := args[0](x)
			return float64(int16(uint16(int64(v)))), err
		}, nil

	case "s32":
		if err := checkN(1); err != nil {
			return nil, err
		}
		return func(x float64) (float64, error) {
			v, err := args[0](x)
			return float64(int32(uint32(int64(v)))), err
		}, nil

	case "abs":
		if err := checkN(1); err != nil {
			return nil, err
		}
		return func(x float64) (float64, error) {
			v, err := args[0](x)
			return math.Abs(v), err
		}, nil

	case "round":
		if err := checkN(1); err != nil {
			return nil, err
		}
		return func(x float64) (float64, error) {
			v, err := args[0](x)
			return math.Round(v), err
		}, nil

	case "floor":
		if err := checkN(1); err != nil {
			return nil, err
		}
		return func(x float64) (float64, error) {
			v, err := args[0](x)
			return math.Floor(v), err
		}, nil

	case "ceil":
		if err := checkN(1); err != nil {
			return nil, err
		}
		return func(x float64) (float64, error) {
			v, err := args[0](x)
			return math.Ceil(v), err
		}, nil

	case "min":
		if err := checkN(2); err != nil {
			return nil, err
		}
		return func(x float64) (float64, error) {
			a, err := args[0](x)
			if err != nil {
				return 0, err
			}
			b, err := args[1](x)
			return math.Min(a, b), err
		}, nil

	case "max":
		if err := checkN(2); err != nil {
			return nil, err
		}
		return func(x float64) (float64, error) {
			a, err := args[0](x)
			if err != nil {
				return 0, err
			}
			b, err := args[1](x)
			return math.Max(a, b), err
		}, nil

	case "clamp":
		if err := checkN(3); err != nil {
			return nil, err
		}
		return func(x float64) (float64, error) {
			v, err := args[0](x)
			if err != nil {
				return 0, err
			}
			lo, err := args[1](x)
			if err != nil {
				return 0, err
			}
			hi, err := args[2](x)
			if err != nil {
				return 0, err
			}
			if v < lo {
				return lo, nil
			}
			if v > hi {
				return hi, nil
			}
			return v, nil
		}, nil

	default:
		return nil, fmt.Errorf("unknown function %q", name)
	}
}
