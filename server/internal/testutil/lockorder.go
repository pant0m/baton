package testutil

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
)

// lockRanks is the row lock order of AGENTS.md ("锁的顺序"). Tables sharing a
// rank (issues/chats, skills/mcp_servers) are never locked together in one
// transaction, so either order between them is accepted.
var lockRanks = map[string]int{
	"workspaces":     1,
	"issue_statuses": 2,
	"workflows":      3,
	"projects":       4,
	"issues":         5,
	"chats":          5,
	"labels":         6,
	"comments":       7,
	"attachments":    8,
	"runtimes":       9,
	"squads":         10,
	"agents":         11,
	"skills":         12,
	"mcp_servers":    12,
	"runs":           13,
	"run_inputs":     14,
}

// membersTable may only be locked before any ranked table (pins, saved views).
const membersTable = "members"

// LockOrderViolation describes one row lock taken out of AGENTS.md order.
type LockOrderViolation struct {
	// Held is the highest ranked table already locked in the transaction.
	Held, HeldQuery string
	// Locked is the table the offending statement locks.
	Locked, LockedQuery string
}

func (v LockOrderViolation) String() string {
	return fmt.Sprintf("locked %s (%s) after %s (%s)", v.Locked, v.LockedQuery, v.Held, v.HeldQuery)
}

type txLocks struct {
	rank             int
	table, queryName string
	// held lists every table locked so far. Locking one of them again after
	// a later rank re-reads rows the transaction may already hold (chat
	// delete re-locks its runs after the run inputs), so it is not reported;
	// the tracer cannot see row identity to tell held rows from new ones.
	held []string
}

// lockOrderTracer checks every statement a pool runs against lockRanks. Pool
// connections run concurrently, so state is kept per backend process: a
// connection runs one statement at a time, and its transaction status at the
// start of each statement tells whether the previous transaction has ended.
type lockOrderTracer struct {
	mu         sync.Mutex
	conns      map[uint32]*txLocks
	violations []LockOrderViolation
}

func newLockOrderTracer() *lockOrderTracer {
	return &lockOrderTracer{conns: map[uint32]*txLocks{}}
}

func (l *lockOrderTracer) TraceQueryStart(ctx context.Context, conn *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	pgConn := conn.PgConn()
	pid := pgConn.PID()
	// 'I' means no transaction is open, so this statement starts a fresh
	// lock scope: either BEGIN or a statement in its own implicit transaction.
	idle := pgConn.TxStatus() == 'I'
	tables := LockedTables(data.SQL)

	l.mu.Lock()
	defer l.mu.Unlock()
	if idle {
		delete(l.conns, pid)
	}
	if len(tables) == 0 {
		return ctx
	}
	state := l.conns[pid]
	if state == nil {
		state = &txLocks{}
		l.conns[pid] = state
	}
	l.check(state, tables, queryName(data.SQL))
	return ctx
}

func (l *lockOrderTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// check records violations for the tables one statement locks and adds them
// to state. Tables of one statement are taken in rank order.
func (l *lockOrderTracer) check(state *txLocks, tables []string, name string) {
	slices.SortStableFunc(tables, func(a, b string) int { return lockRanks[a] - lockRanks[b] })
	for _, table := range tables {
		rank, ranked := lockRanks[table]
		if !ranked && table != membersTable {
			continue
		}
		again := slices.Contains(state.held, table)
		if !again {
			state.held = append(state.held, table)
		}
		switch {
		case again:
		case table == membersTable && state.rank > 0, ranked && rank < state.rank:
			l.violations = append(l.violations, LockOrderViolation{Held: state.table, HeldQuery: state.queryName, Locked: table, LockedQuery: name})
		case rank > state.rank:
			state.rank, state.table, state.queryName = rank, table, name
		}
	}
}

func (l *lockOrderTracer) takeViolations() []LockOrderViolation {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.violations
	l.violations = nil
	return out
}

// reportLockOrder fails t for every distinct violation seen on the pool.
func (l *lockOrderTracer) report(t *testing.T) {
	t.Helper()
	seen := map[LockOrderViolation]bool{}
	for _, v := range l.takeViolations() {
		if seen[v] {
			continue
		}
		seen[v] = true
		t.Errorf("row lock order violation (AGENTS.md 锁的顺序): %s", v)
	}
}

var (
	sqlcName       = regexp.MustCompile(`^\s*-- name: (\w+)`)
	lineComment    = regexp.MustCompile(`--[^\n]*`)
	stringLiteral  = regexp.MustCompile(`'(?:[^']|'')*'`)
	lockingClause  = regexp.MustCompile(`\bfor\s+(?:no\s+key\s+update|update|key\s+share|share)\b(?:\s+of\s+([a-z_][a-z0-9_]*(?:\s*,\s*[a-z_][a-z0-9_]*)*))?`)
	fromKeyword    = regexp.MustCompile(`\bfrom\b`)
	fromClauseEnd  = regexp.MustCompile(`\b(?:where|group|order|limit|offset|having|window|union|intersect|except|for|returning)\b`)
	tableReference = regexp.MustCompile(`(?:\bfrom|\bjoin|,)\s+(?:only\s+)?([a-z_][a-z0-9_.]*)(?:\s+(?:as\s+)?([a-z_][a-z0-9_]*))?`)
)

var notAlias = map[string]bool{
	"on": true, "using": true, "join": true, "inner": true, "left": true, "right": true,
	"full": true, "cross": true, "natural": true, "outer": true, "lateral": true,
	"where": true, "group": true, "order": true, "limit": true, "for": true,
}

func queryName(sql string) string {
	if m := sqlcName.FindStringSubmatch(sql); m != nil {
		return m[1]
	}
	sql = strings.Join(strings.Fields(sql), " ")
	if len(sql) > 80 {
		sql = sql[:80] + "…"
	}
	return sql
}

// LockedTables returns the tables whose rows sql locks with an explicit
// FOR UPDATE / FOR NO KEY UPDATE / FOR SHARE / FOR KEY SHARE clause,
// including clauses inside CTEs and subqueries. It is exported for tests.
func LockedTables(sql string) []string {
	sql = strings.ToLower(lineComment.ReplaceAllString(sql, ""))
	sql = stringLiteral.ReplaceAllStringFunc(sql, func(s string) string { return strings.Repeat(" ", len(s)) })
	clauses := lockingClause.FindAllStringSubmatchIndex(sql, -1)
	if clauses == nil {
		return nil
	}
	depth := make([]int, len(sql)+1)
	for i, d := 0, 0; i < len(sql); i++ {
		if sql[i] == ')' {
			d--
		}
		depth[i] = d
		if sql[i] == '(' {
			d++
		}
	}

	var tables []string
	for _, clause := range clauses {
		at := clause[0]
		from := enclosingFrom(sql, depth, at)
		if from < 0 {
			continue
		}
		refs := fromTables(sql, depth, from, at)
		var only []string
		if clause[2] >= 0 {
			for _, alias := range strings.Split(sql[clause[2]:clause[3]], ",") {
				only = append(only, strings.TrimSpace(alias))
			}
		}
		for alias, table := range refs {
			if only != nil && !slices.Contains(only, alias) {
				continue
			}
			if !slices.Contains(tables, table) {
				tables = append(tables, table)
			}
		}
	}
	slices.Sort(tables)
	return tables
}

// enclosingFrom finds the FROM keyword of the SELECT that owns the locking
// clause at position at: the last FROM before it at the same nesting depth
// with no shallower text in between.
func enclosingFrom(sql string, depth []int, at int) int {
	d := depth[at]
	found := -1
	for _, m := range fromKeyword.FindAllStringIndex(sql[:at], -1) {
		if depth[m[0]] == d {
			found = m[0]
		}
	}
	if found < 0 {
		return -1
	}
	for i := found; i < at; i++ {
		if depth[i] < d {
			return -1
		}
	}
	return found
}

// fromTables maps alias (or table name) to table for the FROM list starting
// at from, ignoring nested subqueries.
func fromTables(sql string, depth []int, from, limit int) map[string]string {
	d := depth[from]
	flat := []byte(sql[from:limit])
	for i := range flat {
		if depth[from+i] != d || flat[i] == '(' || flat[i] == ')' {
			flat[i] = ' '
		}
	}
	list := string(flat)
	if end := fromClauseEnd.FindStringIndex(list[4:]); end != nil {
		list = list[:4+end[0]]
	}
	refs := map[string]string{}
	for _, m := range tableReference.FindAllStringSubmatch(list, -1) {
		table := m[1]
		if i := strings.LastIndexByte(table, '.'); i >= 0 {
			table = table[i+1:]
		}
		alias := m[2]
		if alias == "" || notAlias[alias] {
			alias = table
		}
		refs[alias] = table
	}
	return refs
}
