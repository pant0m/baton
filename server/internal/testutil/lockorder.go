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

// lockRanks is the row lock order between tables and its source of truth;
// docs/architecture/lock-order.md lists the sequence each operation takes.
// Tables sharing a
// rank (issues/chats, skills/mcp_servers) are mutually exclusive: one
// transaction locks rows of at most one of them, which the tracer reports.
var lockRanks = map[string]int{
	"workspaces":                10,
	"im_binding_codes":          11,
	"im_sender_bindings":        12,
	"message_issue_drafts":      15,
	"quick_actions":             18,
	"issue_statuses":            20,
	"workflows":                 30,
	"project_folders":           35,
	"projects":                  40,
	"autopilots":                42,
	"issue_properties":          45,
	"doc_folders":               46,
	"docs":                      48,
	"issues":                    50,
	"chats":                     50,
	"labels":                    60,
	"comments":                  70,
	"attachments":               80,
	"issue_deliverables":        82,
	"runtime_profiles":          85,
	"runtimes":                  90,
	"squads":                    100,
	"agents":                    110,
	"skills":                    120,
	"mcp_servers":               120,
	"agent_private_mcp_servers": 121,
	"plugins":                   120,
	"runs":                      130,
	"run_inputs":                140,
	"doc_comments":              145,
	"wakeups":                   148,
	"peer_asks":                 150,
	"mcp_personal_connections":  160,
	"agent_messaging_channels":  165,
	"plugin_data":               170,
	"workspace_issue_counters":  175,
}

// membersTable may only be locked before any ranked table (pins, saved views).
const membersTable = "members"

// LockOrderViolation describes one row lock taken out of lockRanks order.
type LockOrderViolation struct {
	// Held is the highest ranked table already locked in the transaction.
	Held, HeldQuery string
	// Locked is the table the offending statement locks.
	Locked, LockedQuery string
}

func (v LockOrderViolation) String() string {
	if rank, ok := lockRanks[v.Locked]; ok && rank == lockRanks[v.Held] {
		return fmt.Sprintf("locked %s (%s) in the transaction that locked %s (%s); they share a rank and are mutually exclusive",
			v.Locked, v.LockedQuery, v.Held, v.HeldQuery)
	}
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
	// inserted lists every table the transaction inserted into.
	inserted []string
}

// lockOrderTracer checks every statement a pool runs against lockRanks. Pool
// connections run concurrently, so state is kept per backend process: a
// connection runs one statement at a time, and its transaction status at the
// start of each statement tells whether the previous transaction has ended.
//
// It traces single statements (pgx.QueryTracer) and batches
// (pgx.BatchTracer) alike, and works at table granularity. Per transaction it
// enforces:
//
//   - rank order: no row lock on a table ranked below one already locked;
//   - mutual exclusion: no row locks on two tables of one rank (issues and
//     chats, skills and mcp_servers);
//   - members only before any ranked table.
//
// A row lock is an explicit FOR UPDATE / FOR NO KEY UPDATE / FOR SHARE /
// FOR KEY SHARE clause, or the target of UPDATE or DELETE, which lock the rows
// they change (see LockedTables). INSERT takes no lock on existing rows and is
// not tracked; neither is INSERT ... ON CONFLICT DO UPDATE.
//
// Code review still owns what SQL text cannot show:
//
//   - row order within a table (the "id asc" / "key asc" of AGENTS.md "行锁"), since
//     the tracer never sees row identity;
//   - re-locking a table the transaction already holds after a later rank
//     (chat delete re-locks its runs after the run inputs): the tracer accepts
//     it because it cannot tell held rows from new ones;
//   - an UPDATE or DELETE after a later rank on a table the transaction has
//     inserted into: the tracer accepts it as touching only the new rows, which
//     no other transaction can see (creating an issue holds its dependency
//     start after locking agents);
//   - locks taken by triggers, functions or raw SQL that hides its target
//     table, and statements on a connection that bypasses the tracer.
type lockOrderTracer struct {
	mu         sync.Mutex
	conns      map[uint32]*txLocks
	violations []LockOrderViolation
}

func newLockOrderTracer() *lockOrderTracer {
	return &lockOrderTracer{conns: map[uint32]*txLocks{}}
}

var (
	_ pgx.QueryTracer = (*lockOrderTracer)(nil)
	_ pgx.BatchTracer = (*lockOrderTracer)(nil)
)

func (l *lockOrderTracer) TraceQueryStart(ctx context.Context, conn *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	l.trace(conn, data.SQL)
	return ctx
}

func (l *lockOrderTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// TraceBatchStart checks the queued statements of a batch in order, exactly
// as if each ran through TraceQueryStart. A batch runs inside the open
// transaction, or outside one as a single implicit transaction of its own.
func (l *lockOrderTracer) TraceBatchStart(ctx context.Context, conn *pgx.Conn, data pgx.TraceBatchStartData) context.Context {
	if data.Batch == nil {
		return ctx
	}
	statements := make([]string, 0, len(data.Batch.QueuedQueries))
	for _, query := range data.Batch.QueuedQueries {
		statements = append(statements, query.SQL)
	}
	l.trace(conn, statements...)
	return ctx
}

func (l *lockOrderTracer) TraceBatchQuery(context.Context, *pgx.Conn, pgx.TraceBatchQueryData) {}

func (l *lockOrderTracer) TraceBatchEnd(context.Context, *pgx.Conn, pgx.TraceBatchEndData) {}

// trace checks statements that are about to run on conn, in order.
func (l *lockOrderTracer) trace(conn *pgx.Conn, statements ...string) {
	pgConn := conn.PgConn()
	pid := pgConn.PID()
	// 'I' means no transaction is open, so these statements start a fresh
	// lock scope: either BEGIN or statements in their own implicit transaction.
	idle := pgConn.TxStatus() == 'I'

	l.mu.Lock()
	defer l.mu.Unlock()
	if idle {
		delete(l.conns, pid)
	}
	for _, sql := range statements {
		locks := parseStatementLocks(sql)
		if len(locks.locked) == 0 && len(locks.inserted) == 0 {
			continue
		}
		state := l.conns[pid]
		if state == nil {
			state = &txLocks{}
			l.conns[pid] = state
		}
		l.check(state, locks, queryName(sql))
	}
}

// check records violations for the tables one statement locks and adds them
// to state. Tables of one statement are taken in rank order.
func (l *lockOrderTracer) check(state *txLocks, locks statementLocks, name string) {
	tables := slices.Clone(locks.locked)
	slices.SortStableFunc(tables, func(a, b string) int { return lockRanks[a] - lockRanks[b] })
	for _, table := range tables {
		rank, ranked := lockRanks[table]
		if !ranked && table != membersTable {
			continue
		}
		if slices.Contains(locks.written, table) && !slices.Contains(locks.explicit, table) && slices.Contains(state.inserted, table) {
			// Only writes rows this transaction may have inserted itself.
			continue
		}
		again := slices.Contains(state.held, table)
		if !again {
			state.held = append(state.held, table)
		}
		switch {
		case again:
		case table == membersTable && state.rank > 0, ranked && rank < state.rank,
			// A table sharing the held rank is its mutually exclusive sibling.
			ranked && rank == state.rank && table != state.table:
			l.violations = append(l.violations, LockOrderViolation{Held: state.table, HeldQuery: state.queryName, Locked: table, LockedQuery: name})
		case rank > state.rank:
			state.rank, state.table, state.queryName = rank, table, name
		}
	}
	for _, table := range locks.inserted {
		if !slices.Contains(state.inserted, table) {
			state.inserted = append(state.inserted, table)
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
		t.Errorf("row lock order violation (docs/architecture/lock-order.md): %s", v)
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
	writeTarget    = regexp.MustCompile(`\b(update|delete\s+from)\s+(?:only\s+)?([a-z_][a-z0-9_.]*)`)
	insertTarget   = regexp.MustCompile(`\binsert\s+into\s+(?:only\s+)?([a-z_][a-z0-9_.]*)`)
	precedingWord  = regexp.MustCompile(`([a-z_]+)\s*$`)
)

// notWriteUpdate lists the words that make a following UPDATE part of another
// clause rather than an UPDATE statement: FOR [NO KEY] UPDATE, ON CONFLICT DO
// UPDATE, and ON UPDATE in DDL.
var notWriteUpdate = map[string]bool{"for": true, "key": true, "do": true, "on": true}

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

// LockedTables returns the tables whose rows sql locks: with an explicit
// FOR UPDATE / FOR NO KEY UPDATE / FOR SHARE / FOR KEY SHARE clause, or as
// the target of an UPDATE or DELETE statement, including ones inside CTEs and
// subqueries. It is exported for tests.
func LockedTables(sql string) []string {
	return parseStatementLocks(sql).locked
}

// statementLocks is what one statement does to the rows of each table.
type statementLocks struct {
	// locked is explicit plus written, sorted.
	locked []string
	// explicit tables are locked by a locking clause.
	explicit []string
	// written tables are UPDATE or DELETE targets.
	written []string
	// inserted tables are INSERT targets, which lock no existing row.
	inserted []string
}

func parseStatementLocks(sql string) statementLocks {
	sql = strings.ToLower(lineComment.ReplaceAllString(sql, ""))
	sql = stringLiteral.ReplaceAllStringFunc(sql, func(s string) string { return strings.Repeat(" ", len(s)) })
	out := statementLocks{explicit: explicitLockedTables(sql), written: writtenTables(sql), inserted: insertedTables(sql)}
	out.locked = slices.Clone(out.explicit)
	for _, table := range out.written {
		if !slices.Contains(out.locked, table) {
			out.locked = append(out.locked, table)
		}
	}
	slices.Sort(out.locked)
	return out
}

// explicitLockedTables returns the tables locked by locking clauses in sql,
// which has already been lowercased and stripped of comments and string
// literals.
func explicitLockedTables(sql string) []string {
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

// writtenTables returns the targets of the UPDATE and DELETE statements in
// sql, which has already been lowercased and stripped of comments and string
// literals.
func writtenTables(sql string) []string {
	var tables []string
	for _, m := range writeTarget.FindAllStringSubmatchIndex(sql, -1) {
		if sql[m[2]:m[3]] == "update" {
			if word := precedingWord.FindStringSubmatch(sql[:m[0]]); word != nil && notWriteUpdate[word[1]] {
				continue
			}
		}
		table := sql[m[4]:m[5]]
		if i := strings.LastIndexByte(table, '.'); i >= 0 {
			table = table[i+1:]
		}
		if !slices.Contains(tables, table) {
			tables = append(tables, table)
		}
	}
	return tables
}

// insertedTables returns the targets of the INSERT statements in sql.
func insertedTables(sql string) []string {
	var tables []string
	for _, m := range insertTarget.FindAllStringSubmatch(sql, -1) {
		table := m[1]
		if i := strings.LastIndexByte(table, '.'); i >= 0 {
			table = table[i+1:]
		}
		if !slices.Contains(tables, table) {
			tables = append(tables, table)
		}
	}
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
