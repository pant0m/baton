package migrations_test

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"baton/server/internal/migrations"
	"baton/server/internal/testutil"
	schema "baton/server/migrations"
)

// grandfatheredForeignKeys lists merged migrations that predate the no
// foreign key rule. Migrations are never edited after merge, so each entry
// must be undone by a later migration instead (028 by 036).
var grandfatheredForeignKeys = []string{"028_usage_budgets.up.sql"}

var (
	migrationName   = regexp.MustCompile(`^([0-9]{3})_([a-z0-9_]+)\.(up|down)\.sql$`)
	sqlLineComment  = regexp.MustCompile(`--[^\n]*`)
	sqlBlockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	forbiddenSchema = map[string]*regexp.Regexp{
		"REFERENCES":        regexp.MustCompile(`(?i)\breferences\b`),
		"FOREIGN KEY":       regexp.MustCompile(`(?i)\bforeign\s+key\b`),
		"ON DELETE CASCADE": regexp.MustCompile(`(?i)\bon\s+delete\s+cascade\b`),
		"ON UPDATE CASCADE": regexp.MustCompile(`(?i)\bon\s+update\s+cascade\b`),
	}
)

const foreignKeyCatalogSQL = `SELECT conrelid::regclass::text || '.' || conname FROM pg_constraint
WHERE contype = 'f' AND connamespace = 'public'::regnamespace ORDER BY 1`

func foreignKeys(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, err := pool.Query(t.Context(), foreignKeyCatalogSQL)
	if err != nil {
		t.Fatalf("list foreign keys: %v", err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("list foreign keys: %v", err)
	}
	return names
}

func TestMigratedSchemaHasNoForeignKeys(t *testing.T) {
	if got := foreignKeys(t, testutil.NewDB(t)); len(got) != 0 {
		t.Fatalf("foreign keys after all migrations = %v, want none (AGENTS.md: no foreign keys, no cascades)", got)
	}
}

// migrationsThrough returns the embedded migrations numbered up to last, so a
// test of one migration keeps working after later ones are added.
func migrationsThrough(t *testing.T, last int) fs.FS {
	t.Helper()
	entries, err := fs.ReadDir(schema.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	out := fstest.MapFS{}
	for _, entry := range entries {
		match := migrationName.FindStringSubmatch(entry.Name())
		if match == nil {
			continue
		}
		if number, _ := strconv.Atoi(match[1]); number > last {
			continue
		}
		body, err := fs.ReadFile(schema.FS, entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		out[entry.Name()] = &fstest.MapFile{Data: body}
	}
	return out
}

// 036 must revert cleanly so `make migrate-down` stays symmetric. The test
// migrates to 036 only, so it does not depend on what later migrations do.
func TestMigration036RoundTrips(t *testing.T) {
	ctx := t.Context()
	pool := testutil.NewEmptyDB(t)
	through036 := migrationsThrough(t, 36)
	if _, err := migrations.Up(ctx, pool, through036); err != nil {
		t.Fatalf("migrate to 036: %v", err)
	}
	if got := foreignKeys(t, pool); len(got) != 0 {
		t.Fatalf("foreign keys at 036 = %v, want none", got)
	}
	if reverted, err := migrations.Down(ctx, pool, through036, 1); err != nil || !slices.Equal(reverted, []string{"036_drop_usage_budget_fk"}) {
		t.Fatalf("Down(1) = %v, %v", reverted, err)
	}
	if got := foreignKeys(t, pool); !slices.Equal(got, []string{"workspace_usage_budgets.workspace_usage_budgets_workspace_id_fkey"}) {
		t.Fatalf("foreign keys after reverting 036 = %v", got)
	}
	if applied, err := migrations.Up(ctx, pool, through036); err != nil || !slices.Equal(applied, []string{"036_drop_usage_budget_fk"}) {
		t.Fatalf("re-apply 036 = %v, %v", applied, err)
	}
	if got := foreignKeys(t, pool); len(got) != 0 {
		t.Fatalf("foreign keys after re-applying 036 = %v, want none", got)
	}
}

func TestMigrationFilesDeclareNoForeignKeys(t *testing.T) {
	entries, err := fs.ReadDir(schema.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".up.sql") || slices.Contains(grandfatheredForeignKeys, name) {
			continue
		}
		body, err := fs.ReadFile(schema.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		sql := sqlLineComment.ReplaceAllString(sqlBlockComment.ReplaceAllString(string(body), ""), "")
		for label, pattern := range forbiddenSchema {
			if pattern.MatchString(sql) {
				t.Errorf("%s contains %s; relations are checked in application code (AGENTS.md: no foreign keys, no cascades)", name, label)
			}
		}
	}
}

func TestMigrationFilesAreSequentialPairs(t *testing.T) {
	entries, err := fs.ReadDir(schema.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	type pair struct{ base, up, down string }
	byNumber := map[int]*pair{}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".sql") {
			continue
		}
		match := migrationName.FindStringSubmatch(name)
		if match == nil {
			t.Errorf("%s does not look like NNN_name.up.sql or NNN_name.down.sql", name)
			continue
		}
		number, _ := strconv.Atoi(match[1])
		p := byNumber[number]
		if p == nil {
			p = &pair{base: match[1] + "_" + match[2]}
			byNumber[number] = p
		}
		if base := match[1] + "_" + match[2]; base != p.base {
			t.Errorf("migration %03d has two names: %s and %s", number, p.base, base)
		}
		if match[3] == "up" {
			p.up = name
		} else {
			p.down = name
		}
	}
	if len(byNumber) == 0 {
		t.Fatal("no migration files embedded")
	}
	for number := 1; number <= len(byNumber); number++ {
		p := byNumber[number]
		if p == nil {
			t.Errorf("migration %03d is missing; numbers must run 001..%03d without gaps", number, len(byNumber))
			continue
		}
		if p.up == "" || p.down == "" {
			t.Errorf("migration %s needs both .up.sql and .down.sql, have up=%q down=%q", p.base, p.up, p.down)
		}
	}
}

// TestMergedMigrationsAreUnchanged enforces AGENTS.md "已经合入的迁移不再编辑，
// 要改就加新的": every merged migration file keeps the SHA-256 it was merged
// with, and no file appears among the merged numbers later. The manifest is
// append-only; when a new migration merges, add its two files below and never
// change an existing line.
func TestMergedMigrationsAreUnchanged(t *testing.T) {
	entries, err := fs.ReadDir(schema.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	lastMerged := 0
	for name := range mergedMigrationChecksums {
		match := migrationName.FindStringSubmatch(name)
		if match == nil {
			t.Fatalf("manifest entry %s is not a migration file name", name)
		}
		number, _ := strconv.Atoi(match[1])
		lastMerged = max(lastMerged, number)
	}
	present := map[string]bool{}
	for _, entry := range entries {
		name := entry.Name()
		match := migrationName.FindStringSubmatch(name)
		if match == nil {
			continue
		}
		present[name] = true
		want, merged := mergedMigrationChecksums[name]
		if !merged {
			if number, _ := strconv.Atoi(match[1]); number <= lastMerged {
				t.Errorf("%s is numbered among the merged migrations (001..%03d); add a new migration after %03d instead", name, lastMerged, lastMerged)
			}
			continue
		}
		body, err := fs.ReadFile(schema.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(body)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s changed after merge (sha256 %s, merged %s); revert it and add a new migration instead", name, got, want)
		}
	}
	for name := range mergedMigrationChecksums {
		if !present[name] {
			t.Errorf("merged migration %s was deleted or renamed; merged migrations stay as they are", name)
		}
	}
}

// mergedMigrationChecksums is the SHA-256 of every merged migration file.
// Append-only: see TestMergedMigrationsAreUnchanged.
var mergedMigrationChecksums = map[string]string{
	"001_extensions.down.sql":                      "748bb7f94f150bd3f4afe161141db19eb8cdbf586762ebc5664bfe51ff9901fd",
	"001_extensions.up.sql":                        "6b9d13405012508438e45a4e665e444a10bd8172f56b825a3e5560f8e3329275",
	"002_users.down.sql":                           "de1015707e41d6682186c3440c58b222518e75eae7becfba74346468eefdfc5d",
	"002_users.up.sql":                             "f2fa8be3b9ea27753c12dee2abca0f884e6043ffe7e79aea1d9522b1bd62ac96",
	"003_verification_codes.down.sql":              "27a2d27eee386307637882ff417e83e5a4e3ddc0be4a59b8cb1c66f0d663af12",
	"003_verification_codes.up.sql":                "35344f15942708c83cb055f3a0ad193317f2b5ebb4303bcf2206ff6090e102a5",
	"004_workspaces.down.sql":                      "464779572e44d27a2e16f5575439ff8a7fd694ff6ffee99c31c0b71af0b3ea20",
	"004_workspaces.up.sql":                        "432c431a49cd5600046f205c19e2a314960fb5e9a94428f54c1414d4fe36186d",
	"005_members.down.sql":                         "2f36bd6646934d6c3c89d129dda3e07527a0990044649bc62270255a74e8f5c6",
	"005_members.up.sql":                           "e17218228d2df33340704efa975dbcf72d7f27caed86a6b4a5ff0f43ced2b407",
	"006_access_tokens.down.sql":                   "8a9695dd917f1cf9595777d7f9162c547139620d60e22e2ae23c97efc0dd340f",
	"006_access_tokens.up.sql":                     "67170bdca4af9621aa01e4c641d582e73dbac2e34bbf9df16156a189f712e792",
	"007_access_tokens_user_id_index.down.sql":     "91e527eac6649f2a0c2c06f43a02bd3771ec21f8146049eb4b7f7dc09bbc31e1",
	"007_access_tokens_user_id_index.up.sql":       "66a3bd59dbdd98ada23b68dd78a55f6f81b945cec246a203dc5b1dc4a45b589b",
	"008_issue_statuses.down.sql":                  "e8fbaedb5d0414315ddbf4d7a76d692e80222647cfd8be02cecc97dba8c3368e",
	"008_issue_statuses.up.sql":                    "d3ec33a96259a8a57b9e6223a80ef3dfb6fe7c2466cfab0c9ddfdb64ae571691",
	"009_workflows.down.sql":                       "c22505227f50cef800e84e81840c39c18b3e2a1e92a1775f31225451b272b602",
	"009_workflows.up.sql":                         "86e400da7397573489137ee587a9a2f2cbed8f6c412928d4a099794a15cde4d3",
	"010_projects.down.sql":                        "d90c650d555d2e71f414939f395dc895e66dd07f1449bb0982d841e4ef9de74d",
	"010_projects.up.sql":                          "6f527c909f7fa19e096000e4239be60888c66485430b1e6d86fb8b10cfb9026d",
	"011_issues.down.sql":                          "b8fc83a2e9211ba4ad2860d519f05646192b8a3d3af166d0ab0fb8203e106dd0",
	"011_issues.up.sql":                            "be8e97a928a6665bec973d287852428c178034d7fb4bbe9066045fa9632d1162",
	"012_issue_activities.down.sql":                "45e8d382a3477c339db059a26155e0933d67488f1600fb77a18f4fed1db418a4",
	"012_issue_activities.up.sql":                  "ecaaf14e9d0898cb21cfe027d9e90e82f01b12d671042cdaf0012c58fcad1658",
	"013_activity_public_id.down.sql":              "1130244125d1102f4955dbff97f8b185eb21c0096a9150dff15d4aec5a4040b4",
	"013_activity_public_id.up.sql":                "49d30c0ec6f0f727f9a4355c58387a1d28b194a5c03ff4f57ce6a1947279244f",
	"014_comments.down.sql":                        "1e7c573699737c5c15159373a7fb4b4869c2ca17bec83954bdb10ec05685ea07",
	"014_comments.up.sql":                          "bf5cefd63675a597e74c3a23998bac205aadbcd6a9b17e6c673ac56e3dd917a4",
	"015_attachments.down.sql":                     "40804ced01b901dbd6005d6a3d6171694907be3897987bd733eae854e8c4ef5b",
	"015_attachments.up.sql":                       "4d9af65fec2b7c2c11699dacc62e2feba8406d2d8a143883cb77872c37872077",
	"016_pins.down.sql":                            "419a820271427e8a3cc12fd7448cb5c057a9d46ef39e5ef4aff6092c86947ba9",
	"016_pins.up.sql":                              "97a05acbf52add4aa62925d6416b2e8d0b6b9b2a966273fa3afe657b56137745",
	"017_runtimes.down.sql":                        "64c43d8f3baea2efb9add95ba79429ac6b66cbb113796c4af752ae65d1695770",
	"017_runtimes.up.sql":                          "0310b95bd0b7f68bc6eddfd94efda2a1b61750fd2f1d644653ac85f456d10789",
	"018_agents.down.sql":                          "6e550fcbeb47979e995bc45658fb9bf95e39351a6a9c84b6bcc51915749ce718",
	"018_agents.up.sql":                            "bc4ccd87bfbdbd279b17b57080616c8e33c38632d5f86d51fc1e7bc600e2f6b2",
	"019_skills.down.sql":                          "1a19f27af73960f4b1efad4fc12102a171076002a973a07c6a9897e669b27469",
	"019_skills.up.sql":                            "95830cc89523389e42ca99255454258cd1fc19bdcbd76819727f4a5177dbb8a5",
	"020_mcp_servers.down.sql":                     "6dcddf597ae21d5feda6115734521a21a34f1c63ae92f1e150fb4e752934bfa5",
	"020_mcp_servers.up.sql":                       "a0fe07e6b9be1d6f27994b2397a30de4cbcd2f9d299948ae49c20dd5a77d5644",
	"021_runs.down.sql":                            "83483965f074be6c27aea5aec0a6a09dab43cb627beabded1e276d963f914ae3",
	"021_runs.up.sql":                              "58622238887ac279e6407f438aaf09a226d5f25cb9fed1dbddc5f84bd9b1f6c9",
	"022_run_hygiene.down.sql":                     "8345c79bef1462b245cbfce405917da52b74b6b5ab7c3ecb24ec9723bca50b2e",
	"022_run_hygiene.up.sql":                       "effdb53878bf5df379ac879bf5f454022870f78232a71621ba8622f090e67de7",
	"023_squads.down.sql":                          "4f0a9b02ade950a6b07c0dfdbae00af5a14466f7c62e192d04557864f5f79dc9",
	"023_squads.up.sql":                            "0f1db47997bd207c3f87afd99e2d78d5d4d571c70985c9649a50fbec27919aef",
	"024_chats.down.sql":                           "5220f69ba2bd245fb432b1fdcd116a38eb282c8b1639eeb88c0772a42e67ee57",
	"024_chats.up.sql":                             "756bd6ee96d8e3fba0b1fbd68a544a9625ced13f472eda1f2751ee26bde2983e",
	"025_runs_collaboration_and_steering.down.sql": "d0a86f2c08560c27c594bdfdf7481ef5d58bfd69c8fcfbe816c35ccef69eb58f",
	"025_runs_collaboration_and_steering.up.sql":   "2dae792b57d9ba99602079e4c476b1850a47c7d7fd4e5ae45a923033eab3fa11",
	"026_local_worktree_mode.down.sql":             "1d1c86980837cb6c61b25b526b1019fffc38bd6b4f0771c52582471e1079b1a8",
	"026_local_worktree_mode.up.sql":               "01c310bc615f17d84ad6ffb0a8c7da82d5520d67ad507caa1dce04cfcb2b9801",
	"027_run_context_receipt.down.sql":             "cfaf40aa72a8b68c64dd812170da7c18f824520001ea99cd19baf8036acaa852",
	"027_run_context_receipt.up.sql":               "b622ec9f9a6909adc3fdb29d2370376c4abc1ccc6be5e9238e88642b68666bab",
	"028_usage_budgets.down.sql":                   "e3b1a81e49882e889ae80f617f7e6dba0a9c7845289fa9cb17c938b69fed8156",
	"028_usage_budgets.up.sql":                     "8e65b185f559f33e6587da68d98324f4223945b2ae1ea557a99ade097302647a",
	"029_labels.down.sql":                          "c125f9d67c99a523af85b7abf111a472deae660f9ae73be4255bdec658ce32f1",
	"029_labels.up.sql":                            "7c9fb511046e59ac01c8a1985bef164c932584874f77db13d92b32d324f13d40",
	"030_chat_issue_receipts.down.sql":             "35584289e6f60cff0f0bb7efae0eb51dd712c96f030404ecbd9d6d050125c5b6",
	"030_chat_issue_receipts.up.sql":               "e8f432c8131c5e33ea9ee3fe77e01be56c45c76a0bfaf03b16adc2f77572c967",
	"031_issue_reviews.down.sql":                   "eea4e0ca94e5fea7dbbc71965f7ca86ea780826070cc9436c2d79ab470f0d0cb",
	"031_issue_reviews.up.sql":                     "dcecbdee686c6ff3375eda7f9a117bb6795d948d16d3a89b80767c5f1ddf1200",
	"032_run_delivery_tracking.down.sql":           "2ebb78dc408de1ee9db0d1a691db5ab36027a13243e45e083eb75b3dca94e899",
	"032_run_delivery_tracking.up.sql":             "11876a277aa32594ca8d1fb973a3d244e35707b43b8c410e8fcd3e04c9950380",
	"033_issue_dependencies.down.sql":              "4dfbf38a8afbb27f0343f8c16fc0f11d76f10cbbd083e92180401e02388df5ad",
	"033_issue_dependencies.up.sql":                "e8d01f13291172bb524bd1f839060eb98461eba1755bf4972662f2f1958af6f2",
	"034_issue_views.down.sql":                     "89a974cf8a54957fcd91f81247e36ef6cdc3c31e3853f831840683f82690f3e1",
	"034_issue_views.up.sql":                       "9e99f0c0df8affd52a01fac45ecf1ff4166a696b1a452487eb71044597be4f70",
	"035_run_directory_wait.down.sql":              "8e28380fe15f6d5babda717dac29c66489684c82e4c55368958833a0bfdb68af",
	"035_run_directory_wait.up.sql":                "e2ea3868953f6836c8374d2a25d886bc8ae4fb9ceca3127f8d7abafa49e54609",
	"036_drop_usage_budget_fk.down.sql":            "0e938c4868632410a0ec760bde3fed23f6f142b561d506af5b14fcee8e88febf",
	"036_drop_usage_budget_fk.up.sql":              "df031bbfa1735ee8fecd9f7bacef461fe7f431e23888d5977842fc14cdddd27b",
	"037_normalize_run_events.down.sql":            "97bc48164de8d6039aca5072b2689e628f0c29e5fe27bb8863290daed7657ca1",
	"037_normalize_run_events.up.sql":              "e3f00b53459ad8f939bff8f37a65472d0aafc5deaf5eb96cc69f1b27e2e68155",
	"038_p1_guardrails_ship_squads.down.sql":       "928cfdcdc8c936b31160b9c7dc1ca5fb7c27af0ab7b956fce5d6c1ef855d2583",
	"038_p1_guardrails_ship_squads.up.sql":         "98bb48b94434e701f5f9301109f4f02d228ed78d64ee1684143218f02317783a",
	"039_p2_sessions_oauth_webhooks.down.sql":      "dd6ff801266beffc1d84a2fed63529c792471bc435a6fd9f795015907be4d3ca",
	"039_p2_sessions_oauth_webhooks.up.sql":        "53c0487aa8e81a854ecf35e07e405ace51435cc25b8b3c8d56f7ef7c956ef9d1",
}
