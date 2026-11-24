package manifest

import (
	"fmt"
	"regexp"
	"strings"
)

// Snowflake queries are validated without a Snowflake parser: Flutics checks
// the statement shape lexically (one read-only SELECT/WITH statement) and
// Snowflake enforces privileges for the role the query names.

// snowflakeIdentRe matches unquoted Snowflake identifiers (roles, warehouses,
// databases, schemas). Quoted identifiers are not accepted.
var snowflakeIdentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$]{0,254}$`)

// ValidSnowflakeIdent reports whether s is an unquoted Snowflake identifier.
func ValidSnowflakeIdent(s string) bool { return snowflakeIdentRe.MatchString(s) }

// Words that write, change session state, run code or touch stages. They are
// rejected anywhere outside string literals and quoted identifiers.
var snowflakeDenied = map[string]bool{
	"INSERT": true, "UPDATE": true, "DELETE": true, "MERGE": true, "TRUNCATE": true,
	"CREATE": true, "ALTER": true, "DROP": true, "UNDROP": true,
	"GRANT": true, "REVOKE": true, "COPY": true, "PUT": true, "REMOVE": true,
	"CALL": true, "EXECUTE": true, "PROCEDURE": true, "USE": true, "SET": true, "UNSET": true,
	"BEGIN": true, "COMMIT": true, "ROLLBACK": true, "IDENTIFIER": true,
}

type sfScan struct {
	out   strings.Builder
	names []string
	words []string
	semi  int // byte offset of the first top-level ';' (-1 if none)
}

// scanSnowflake walks Snowflake SQL, skipping string literals ('...' with ”
// and backslash escapes, $$...$$), quoted identifiers and comments (--, //,
// /* */). It replaces :name placeholders with ? (one bind per occurrence) and
// collects bare words. A colon right after an identifier, quote, ] or ) is
// Snowflake's semi-structured path operator (v:field), not a placeholder.
func scanSnowflake(sql string) (*sfScan, error) {
	s := &sfScan{semi: -1}
	n := len(sql)
	for i := 0; i < n; {
		c := sql[i]
		switch {
		case c == '\'':
			j := i + 1
			for ; j < n; j++ {
				if sql[j] == '\\' {
					j++
					continue
				}
				if sql[j] == '\'' {
					if j+1 < n && sql[j+1] == '\'' {
						j++
						continue
					}
					break
				}
			}
			if j >= n {
				return nil, fmt.Errorf("unterminated string literal")
			}
			s.out.WriteString(sql[i : j+1])
			i = j + 1
		case c == '"':
			j := i + 1
			for ; j < n; j++ {
				if sql[j] == '"' {
					if j+1 < n && sql[j+1] == '"' {
						j++
						continue
					}
					break
				}
			}
			if j >= n {
				return nil, fmt.Errorf("unterminated quoted identifier")
			}
			s.out.WriteString(sql[i : j+1])
			i = j + 1
		case c == '$' && i+1 < n && sql[i+1] == '$':
			end := strings.Index(sql[i+2:], "$$")
			if end < 0 {
				return nil, fmt.Errorf("unterminated $$ string")
			}
			s.out.WriteString(sql[i : i+2+end+2])
			i += 2 + end + 2
		case (c == '-' && i+1 < n && sql[i+1] == '-') || (c == '/' && i+1 < n && sql[i+1] == '/'):
			j := strings.IndexByte(sql[i:], '\n')
			if j < 0 {
				j = n - i
			}
			s.out.WriteString(sql[i : i+j])
			i += j
		case c == '/' && i+1 < n && sql[i+1] == '*':
			j := strings.Index(sql[i+2:], "*/")
			if j < 0 {
				return nil, fmt.Errorf("unterminated comment")
			}
			s.out.WriteString(sql[i : i+j+4])
			i += j + 4
		case c == ':' && i+1 < n && sql[i+1] == ':':
			s.out.WriteString("::")
			i += 2
		case c == ':' && i+1 < n && isIdentStart(sql[i+1]) && !(i > 0 && isPathLeft(sql[i-1])):
			j := i + 1
			for j < n && isIdentChar(sql[j]) {
				j++
			}
			s.names = append(s.names, sql[i+1:j])
			s.out.WriteByte('?')
			i = j
		case isIdentStart(c):
			j := i + 1
			for j < n && (isIdentChar(sql[j]) || sql[j] == '$') {
				j++
			}
			s.words = append(s.words, strings.ToUpper(sql[i:j]))
			s.out.WriteString(sql[i:j])
			i = j
		case c == ';':
			if s.semi < 0 {
				s.semi = s.out.Len()
			}
			s.out.WriteByte(c)
			i++
		default:
			s.out.WriteByte(c)
			i++
		}
	}
	return s, nil
}

func isPathLeft(c byte) bool { return isIdentChar(c) || c == '"' || c == ']' || c == ')' || c == '$' }

// RewriteSnowflakePlaceholders converts :name placeholders into ? binds.
// Names lists one entry per occurrence, in order.
func RewriteSnowflakePlaceholders(sql string) (Rewritten, error) {
	s, err := scanSnowflake(sql)
	if err != nil {
		return Rewritten{}, err
	}
	out := s.out.String()
	if s.semi >= 0 && strings.TrimSpace(out[s.semi+1:]) == "" {
		out = strings.TrimRight(out[:s.semi], " \t\r\n")
	}
	return Rewritten{SQL: out, Names: s.names}, nil
}

// CheckSnowflakeSelect verifies that sql is a single read-only SELECT (or
// WITH ... SELECT) statement.
func CheckSnowflakeSelect(sql string) error {
	s, err := scanSnowflake(sql)
	if err != nil {
		return err
	}
	if s.semi >= 0 && strings.TrimSpace(s.out.String()[s.semi+1:]) != "" {
		return fmt.Errorf("exactly one statement is allowed")
	}
	if len(s.words) == 0 || (s.words[0] != "SELECT" && s.words[0] != "WITH") {
		return fmt.Errorf("only SELECT or WITH ... SELECT is allowed on Snowflake connections")
	}
	for _, w := range s.words {
		if snowflakeDenied[w] {
			return fmt.Errorf("%s is not allowed in Snowflake queries (quote the name if it is a column)", w)
		}
		if strings.HasPrefix(w, "SYSTEM$") {
			return fmt.Errorf("%s is not allowed in Snowflake queries", strings.ToLower(w))
		}
	}
	return nil
}
