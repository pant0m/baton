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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	"001_extensions.down.sql":                          "748bb7f94f150bd3f4afe161141db19eb8cdbf586762ebc5664bfe51ff9901fd",
	"001_extensions.up.sql":                            "6b9d13405012508438e45a4e665e444a10bd8172f56b825a3e5560f8e3329275",
	"002_users.down.sql":                               "de1015707e41d6682186c3440c58b222518e75eae7becfba74346468eefdfc5d",
	"002_users.up.sql":                                 "f2fa8be3b9ea27753c12dee2abca0f884e6043ffe7e79aea1d9522b1bd62ac96",
	"003_verification_codes.down.sql":                  "27a2d27eee386307637882ff417e83e5a4e3ddc0be4a59b8cb1c66f0d663af12",
	"003_verification_codes.up.sql":                    "35344f15942708c83cb055f3a0ad193317f2b5ebb4303bcf2206ff6090e102a5",
	"004_workspaces.down.sql":                          "464779572e44d27a2e16f5575439ff8a7fd694ff6ffee99c31c0b71af0b3ea20",
	"004_workspaces.up.sql":                            "432c431a49cd5600046f205c19e2a314960fb5e9a94428f54c1414d4fe36186d",
	"005_members.down.sql":                             "2f36bd6646934d6c3c89d129dda3e07527a0990044649bc62270255a74e8f5c6",
	"005_members.up.sql":                               "e17218228d2df33340704efa975dbcf72d7f27caed86a6b4a5ff0f43ced2b407",
	"006_access_tokens.down.sql":                       "8a9695dd917f1cf9595777d7f9162c547139620d60e22e2ae23c97efc0dd340f",
	"006_access_tokens.up.sql":                         "67170bdca4af9621aa01e4c641d582e73dbac2e34bbf9df16156a189f712e792",
	"007_access_tokens_user_id_index.down.sql":         "91e527eac6649f2a0c2c06f43a02bd3771ec21f8146049eb4b7f7dc09bbc31e1",
	"007_access_tokens_user_id_index.up.sql":           "66a3bd59dbdd98ada23b68dd78a55f6f81b945cec246a203dc5b1dc4a45b589b",
	"008_issue_statuses.down.sql":                      "e8fbaedb5d0414315ddbf4d7a76d692e80222647cfd8be02cecc97dba8c3368e",
	"008_issue_statuses.up.sql":                        "d3ec33a96259a8a57b9e6223a80ef3dfb6fe7c2466cfab0c9ddfdb64ae571691",
	"009_workflows.down.sql":                           "c22505227f50cef800e84e81840c39c18b3e2a1e92a1775f31225451b272b602",
	"009_workflows.up.sql":                             "86e400da7397573489137ee587a9a2f2cbed8f6c412928d4a099794a15cde4d3",
	"010_projects.down.sql":                            "d90c650d555d2e71f414939f395dc895e66dd07f1449bb0982d841e4ef9de74d",
	"010_projects.up.sql":                              "6f527c909f7fa19e096000e4239be60888c66485430b1e6d86fb8b10cfb9026d",
	"011_issues.down.sql":                              "b8fc83a2e9211ba4ad2860d519f05646192b8a3d3af166d0ab0fb8203e106dd0",
	"011_issues.up.sql":                                "be8e97a928a6665bec973d287852428c178034d7fb4bbe9066045fa9632d1162",
	"012_issue_activities.down.sql":                    "45e8d382a3477c339db059a26155e0933d67488f1600fb77a18f4fed1db418a4",
	"012_issue_activities.up.sql":                      "ecaaf14e9d0898cb21cfe027d9e90e82f01b12d671042cdaf0012c58fcad1658",
	"013_activity_public_id.down.sql":                  "1130244125d1102f4955dbff97f8b185eb21c0096a9150dff15d4aec5a4040b4",
	"013_activity_public_id.up.sql":                    "49d30c0ec6f0f727f9a4355c58387a1d28b194a5c03ff4f57ce6a1947279244f",
	"014_comments.down.sql":                            "1e7c573699737c5c15159373a7fb4b4869c2ca17bec83954bdb10ec05685ea07",
	"014_comments.up.sql":                              "bf5cefd63675a597e74c3a23998bac205aadbcd6a9b17e6c673ac56e3dd917a4",
	"015_attachments.down.sql":                         "40804ced01b901dbd6005d6a3d6171694907be3897987bd733eae854e8c4ef5b",
	"015_attachments.up.sql":                           "4d9af65fec2b7c2c11699dacc62e2feba8406d2d8a143883cb77872c37872077",
	"016_pins.down.sql":                                "419a820271427e8a3cc12fd7448cb5c057a9d46ef39e5ef4aff6092c86947ba9",
	"016_pins.up.sql":                                  "97a05acbf52add4aa62925d6416b2e8d0b6b9b2a966273fa3afe657b56137745",
	"017_runtimes.down.sql":                            "64c43d8f3baea2efb9add95ba79429ac6b66cbb113796c4af752ae65d1695770",
	"017_runtimes.up.sql":                              "0310b95bd0b7f68bc6eddfd94efda2a1b61750fd2f1d644653ac85f456d10789",
	"018_agents.down.sql":                              "6e550fcbeb47979e995bc45658fb9bf95e39351a6a9c84b6bcc51915749ce718",
	"018_agents.up.sql":                                "bc4ccd87bfbdbd279b17b57080616c8e33c38632d5f86d51fc1e7bc600e2f6b2",
	"019_skills.down.sql":                              "1a19f27af73960f4b1efad4fc12102a171076002a973a07c6a9897e669b27469",
	"019_skills.up.sql":                                "95830cc89523389e42ca99255454258cd1fc19bdcbd76819727f4a5177dbb8a5",
	"020_mcp_servers.down.sql":                         "6dcddf597ae21d5feda6115734521a21a34f1c63ae92f1e150fb4e752934bfa5",
	"020_mcp_servers.up.sql":                           "a0fe07e6b9be1d6f27994b2397a30de4cbcd2f9d299948ae49c20dd5a77d5644",
	"021_runs.down.sql":                                "83483965f074be6c27aea5aec0a6a09dab43cb627beabded1e276d963f914ae3",
	"021_runs.up.sql":                                  "58622238887ac279e6407f438aaf09a226d5f25cb9fed1dbddc5f84bd9b1f6c9",
	"022_run_hygiene.down.sql":                         "8345c79bef1462b245cbfce405917da52b74b6b5ab7c3ecb24ec9723bca50b2e",
	"022_run_hygiene.up.sql":                           "effdb53878bf5df379ac879bf5f454022870f78232a71621ba8622f090e67de7",
	"023_squads.down.sql":                              "4f0a9b02ade950a6b07c0dfdbae00af5a14466f7c62e192d04557864f5f79dc9",
	"023_squads.up.sql":                                "0f1db47997bd207c3f87afd99e2d78d5d4d571c70985c9649a50fbec27919aef",
	"024_chats.down.sql":                               "5220f69ba2bd245fb432b1fdcd116a38eb282c8b1639eeb88c0772a42e67ee57",
	"024_chats.up.sql":                                 "756bd6ee96d8e3fba0b1fbd68a544a9625ced13f472eda1f2751ee26bde2983e",
	"025_runs_collaboration_and_steering.down.sql":     "d0a86f2c08560c27c594bdfdf7481ef5d58bfd69c8fcfbe816c35ccef69eb58f",
	"025_runs_collaboration_and_steering.up.sql":       "2dae792b57d9ba99602079e4c476b1850a47c7d7fd4e5ae45a923033eab3fa11",
	"026_local_worktree_mode.down.sql":                 "1d1c86980837cb6c61b25b526b1019fffc38bd6b4f0771c52582471e1079b1a8",
	"026_local_worktree_mode.up.sql":                   "01c310bc615f17d84ad6ffb0a8c7da82d5520d67ad507caa1dce04cfcb2b9801",
	"027_run_context_receipt.down.sql":                 "cfaf40aa72a8b68c64dd812170da7c18f824520001ea99cd19baf8036acaa852",
	"027_run_context_receipt.up.sql":                   "b622ec9f9a6909adc3fdb29d2370376c4abc1ccc6be5e9238e88642b68666bab",
	"028_usage_budgets.down.sql":                       "e3b1a81e49882e889ae80f617f7e6dba0a9c7845289fa9cb17c938b69fed8156",
	"028_usage_budgets.up.sql":                         "8e65b185f559f33e6587da68d98324f4223945b2ae1ea557a99ade097302647a",
	"029_labels.down.sql":                              "c125f9d67c99a523af85b7abf111a472deae660f9ae73be4255bdec658ce32f1",
	"029_labels.up.sql":                                "7c9fb511046e59ac01c8a1985bef164c932584874f77db13d92b32d324f13d40",
	"030_chat_issue_receipts.down.sql":                 "35584289e6f60cff0f0bb7efae0eb51dd712c96f030404ecbd9d6d050125c5b6",
	"030_chat_issue_receipts.up.sql":                   "e8f432c8131c5e33ea9ee3fe77e01be56c45c76a0bfaf03b16adc2f77572c967",
	"031_issue_reviews.down.sql":                       "eea4e0ca94e5fea7dbbc71965f7ca86ea780826070cc9436c2d79ab470f0d0cb",
	"031_issue_reviews.up.sql":                         "dcecbdee686c6ff3375eda7f9a117bb6795d948d16d3a89b80767c5f1ddf1200",
	"032_run_delivery_tracking.down.sql":               "2ebb78dc408de1ee9db0d1a691db5ab36027a13243e45e083eb75b3dca94e899",
	"032_run_delivery_tracking.up.sql":                 "11876a277aa32594ca8d1fb973a3d244e35707b43b8c410e8fcd3e04c9950380",
	"033_issue_dependencies.down.sql":                  "4dfbf38a8afbb27f0343f8c16fc0f11d76f10cbbd083e92180401e02388df5ad",
	"033_issue_dependencies.up.sql":                    "e8d01f13291172bb524bd1f839060eb98461eba1755bf4972662f2f1958af6f2",
	"034_issue_views.down.sql":                         "89a974cf8a54957fcd91f81247e36ef6cdc3c31e3853f831840683f82690f3e1",
	"034_issue_views.up.sql":                           "9e99f0c0df8affd52a01fac45ecf1ff4166a696b1a452487eb71044597be4f70",
	"035_run_directory_wait.down.sql":                  "8e28380fe15f6d5babda717dac29c66489684c82e4c55368958833a0bfdb68af",
	"035_run_directory_wait.up.sql":                    "e2ea3868953f6836c8374d2a25d886bc8ae4fb9ceca3127f8d7abafa49e54609",
	"036_drop_usage_budget_fk.down.sql":                "0e938c4868632410a0ec760bde3fed23f6f142b561d506af5b14fcee8e88febf",
	"036_drop_usage_budget_fk.up.sql":                  "df031bbfa1735ee8fecd9f7bacef461fe7f431e23888d5977842fc14cdddd27b",
	"037_normalize_run_events.down.sql":                "97bc48164de8d6039aca5072b2689e628f0c29e5fe27bb8863290daed7657ca1",
	"037_normalize_run_events.up.sql":                  "e3f00b53459ad8f939bff8f37a65472d0aafc5deaf5eb96cc69f1b27e2e68155",
	"038_p1_guardrails_ship_squads.down.sql":           "928cfdcdc8c936b31160b9c7dc1ca5fb7c27af0ab7b956fce5d6c1ef855d2583",
	"038_p1_guardrails_ship_squads.up.sql":             "98bb48b94434e701f5f9301109f4f02d228ed78d64ee1684143218f02317783a",
	"039_p2_sessions_oauth_webhooks.down.sql":          "dd6ff801266beffc1d84a2fed63529c792471bc435a6fd9f795015907be4d3ca",
	"039_p2_sessions_oauth_webhooks.up.sql":            "53c0487aa8e81a854ecf35e07e405ace51435cc25b8b3c8d56f7ef7c956ef9d1",
	"040_ux_chief_of_staff_and_about_me.down.sql":      "3a6a07e8813bf35ae5f419952c413d6395878931703eb149e307e94c8ee0301f",
	"040_ux_chief_of_staff_and_about_me.up.sql":        "388009cb5fbf381c68bf0e8250eb65151bd890c3f497c49da3b8d2354922530c",
	"041_team_mode_and_ux_v4.down.sql":                 "baee76b0bc6d7b7a5e4d1789fffe45f76fb82579a724b9376998f6385865ad85",
	"041_team_mode_and_ux_v4.up.sql":                   "39db8852466ed855f413a5b75b94fc0ec5b9ed43a5d2bd27e7d3bb5f7e68a7c7",
	"042_avatars.down.sql":                             "56ce39e8c448b944ef7bc8ee42685e8083a1793654bcfc3c0a7bd5f363bcdc40",
	"042_avatars.up.sql":                               "0a55074ee618864fc845174073dcf1fc9acadd7dd2bad5c96946a08c3aeb2674",
	"043_skill_auto_bind.down.sql":                     "9144c44b0b0a854e1217f3bc616c866b6d9aace96b81ae913b5a0558adf4ddc9",
	"043_skill_auto_bind.up.sql":                       "8d4fef876823cc45ff707db845bdebe5e3d645cfbe9da370d985664450e68555",
	"044_workspace_code_notifications_weixin.down.sql": "b95502c3b8d78f4121d3ced7a707ceadc179f5139268d6747e37d3dedba14b48",
	"044_workspace_code_notifications_weixin.up.sql":   "d16cff1ac26d779bd4fa710fe18b2c2e14fa79c237082134a570350dfb2a395e",
	"045_v070_harness_plugins_inbox_vcs_autopilots_quick_actions.down.sql": "846587a2d8683e78f0523bc599bb31d2754d948bbe5450090d62a0298bf4a72c",
	"045_v070_harness_plugins_inbox_vcs_autopilots_quick_actions.up.sql":   "14f42c9d3a394076223a98061c498b638a0a13dc073842b1af187991d910c7b8",
	"046_v080_failover_diff_review_git_plugins.down.sql":                   "ed172c490fbcf1dbc229a8e0cde13cfb6ed37c25b2b1859957f03aad08261c71",
	"046_v080_failover_diff_review_git_plugins.up.sql":                     "23ab2714b9ba6b575458c54c2d4bde4ef0c6bba175e1436a2260447a23381dc1",
	"047_issue_view_swimlane_layout.down.sql":                              "0be0c5aa352c307fdc244836bb0f4616c8cc5992d6f5268c53670325a872b95e",
	"047_issue_view_swimlane_layout.up.sql":                                "8443796b4badbe2bc39114e6cde55bf09e56aeb2b4c56d464bd43552fbe47d2f",
	"048_v090_issue_types_summon_health.down.sql":                          "fc61fb8aa7cee2b6fd685defd63f3b583b22a312b39d4781ad0bffaa3dd6ee6d",
	"048_v090_issue_types_summon_health.up.sql":                            "70a0528acd99e000806af874e6be5eb0f215c580230c293c48b7f7c4cdedfbd1",
	"049_v100_phase1_profiles_environments.down.sql":                       "743ab460f1327609df25c7096210c6480ac03b562b1ad10c6db2657e5dd86454",
	"049_v100_phase1_profiles_environments.up.sql":                         "ae0e8e948dd1d163f2821f7c9ac864dca5a1f26ff0b95f3c95f3ce18f0beda7e",
	"050_v100_phase2_docs_deliverables.down.sql":                           "8823b6a537d7b758c1753e5c7377d699ad66e59c676429bd90d8c8f99793d366",
	"050_v100_phase2_docs_deliverables.up.sql":                             "8fcc2cd2f2399b718ecfdfef441b55e79918dc59c112faa666a0c958441d4bf1",
	"051_v100_phase3_triage_gantt_wakeups.down.sql":                        "e8264f882dbb9f267e29494f60dce6d7c1402f1178b1649937e3b88850d610dd",
	"051_v100_phase3_triage_gantt_wakeups.up.sql":                          "f9f27b805ff86c7c91b35263412f1fbdd16899a8ddf1fa8c9448a62d9ec80170",
	"052_v100_phase4_search_im_oauth_mcp.down.sql":                         "fcb5a11f824a84aa48ca7399c9c1f5925c67ef900b16185c93d3b4b773c42014",
	"052_v100_phase4_search_im_oauth_mcp.up.sql":                           "cf145413525786c2c2a8fb338da75365252372d169d1656f6e906cee9f7f14f8",
	"053_v100_phase5_dashboard_security_isolation.down.sql":                "eec352353f161676ddab67a633911812afaaf691b9c1d3577e6cb5712d8da3b0",
	"053_v100_phase5_dashboard_security_isolation.up.sql":                  "1d1e4ed6cfbe44f51b7bf22ce34f3039fdd2b65a483907f976d48f0936a0df74",
	"054_v110_cross_harness_handoff.down.sql":                              "144458371a61fc1e7b348ae0449f88e53313bd85ef3f740b15dc2fab360bdeb5",
	"054_v110_cross_harness_handoff.up.sql":                                "48e88cab92dc8a032b7b5a311b05e0275557f052bc094365b0b3e6f85b2985e7",
	"055_v111_per_harness_sessions.down.sql":                               "f1f07c4dd7220c3e0f74879f54382237cc0e2ce110c9a3ff4f519a9152d6cf8f",
	"055_v111_per_harness_sessions.up.sql":                                 "9f7e2aea8342869792b1febe500d1cec7662ae7e3cc63d18789483353c5bfb92",
	"056_delivery_acceptance.down.sql":                                     "520f5e4fc015866bb9aa10d0b11a1133150578f9d5304cf3ba4fafbc666b6050",
	"056_delivery_acceptance.up.sql":                                       "141a56988fea9233b88eeaa600c21dd355e4c72eb36517ff4da70eeb824160b0",
	"057_cumulative_run_diff.down.sql":                                     "1a56dc391dd9fc621db470312cb1faf2eebff086ee880b5a6e13eec7e4739c88",
	"057_cumulative_run_diff.up.sql":                                       "2be0746a687da291f4da65c7a51e222e59d352d2be24d8891906136e2c34f496",
	"058_doc_history.down.sql":                                             "da05d432db99895ee4392eef7c2b5450260934b0a107f2b6132b551dcd4d55f5",
	"058_doc_history.up.sql":                                               "c736ebd955380119a4a568a2e9bbd237188dc0fe94160cb8f444f8aecddc1310",
	"059_doc_discussions.down.sql":                                         "32d92d320ec340bf2e50badbf344ff6c16c3169e64b55f82ad2bf9f2551b6145",
	"059_doc_discussions.up.sql":                                           "2e0c43e477f873a783f894c2ca268eb5fb0efc157a00d31618845ea277bb9f1b",
	"060_doc_reply_notices.down.sql":                                       "6434f2395f70ba59cc37bf834706a498ac84bcd2d7e20654ed2224510092feec",
	"060_doc_reply_notices.up.sql":                                         "32fe8bd29eae05e205e37ed80c374e3aac98166314aa956812c6f2701e458acb",
	"061_doc_revision_pins.down.sql":                                       "d6e23dcbc53cc5a00da08861cb1dde7aa3c57060d7a3f38241597d4de72f725a",
	"061_doc_revision_pins.up.sql":                                         "35edfc579c3bdcad77e3c9947f2c4db60b354f435d26df3f0d40d9611be470c4",
	"062_doc_attachment_references.down.sql":                               "40da83c0c384d6ad82b3941299b98b17386516097cdd2ee39dc188648b45784c",
	"062_doc_attachment_references.up.sql":                                 "4979b65446a688c66760d6cf27e6860e454542694c5781ae604d8ba9768141e4",
	"063_doc_collab.down.sql":                                              "5117c85c7ee0e43335a60ab58b4505c6ce78cf0f51cf503016488b16bbdfee25",
	"063_doc_collab.up.sql":                                                "fc445903ee7ef439c29f7f7b072ef8ee3f96d071f561c48148ac7235c89e7721",
	"064_member_visible_issues.down.sql":                                   "63c8fa3dfa27f97469a9e4ad8820c927ae7502481057e88c0f75fa88fe360c90",
	"064_member_visible_issues.up.sql":                                     "a577058a56e9e9b134f781423beaf8e64173d8fe600946d84bdf90c53502323c",
	"065_chat_message_follow_ups.down.sql":                                 "418e7155878011ded9332c0faf3b725edfdbaefb403045b86a2b9b6937d1d8f9",
	"065_chat_message_follow_ups.up.sql":                                   "af166c10f6c8936fa00695f076aea3202180e4e4aa42cc52e1144f5d84652c8d",
	"066_project_workflow.down.sql":                                        "1a483ffe019f5cb93075bc8188cc44dd8d3818074a6c233c4a81316ad7a0a5a1",
	"066_project_workflow.up.sql":                                          "fa98c31d7a43eb1518e7f3138b69d670714579ed71423bc6795a0e08ba421865",
	"067_wakeup_conditions.down.sql":                                       "202d23dc57a8c2e84551734f884f85ba813c8eab1482aa5766045534ded2dfa3",
	"067_wakeup_conditions.up.sql":                                         "2ab42528c66f8caaf487f1f17b60b4f3c3a2c07707b341d898b84bc80ef834cb",
	"068_chat_attachments.down.sql":                                        "77b6ecc57f0eac9460c2af9d278ea9c7e204dd1500c98e1e50a8dbba36505af7",
	"068_chat_attachments.up.sql":                                          "a5c62b736ff3f77a786e8f07e980b01a7ebb2f73eae80aa88d70c3b24286db4d",
	"069_comment_steering.down.sql":                                        "448555ca0fba2ecee24e75152d2aa3c8b376f159b7498520a8e3160f3538fbfa",
	"069_comment_steering.up.sql":                                          "689acc294c7a8139941adf233fa1e2bd34d365ae89e1459e513297ee78cd6fd5",
	"070_wakeup_rules.down.sql":                                            "301746754ef157b674ff46816c732dfcc1398be2e042247102a897f9e9138494",
	"070_wakeup_rules.up.sql":                                              "9b0b6c57aa5913432a6e8c6aa6e0647d8f61d88490cbe503290fb5c7f747250e",
	"071_issue_start_deferral.down.sql":                                    "52abacb38ab72a4bdd52709c9e3db31661cacdba0505cf8b056f1813b508a2a9",
	"071_issue_start_deferral.up.sql":                                      "9aa25d10279fc70eaad0a6230bccc2a364bf74dcfb7f28304f6db17521ce2880",
	"072_chat_user_state.down.sql":                                         "c90e61adc7b00b58fc84e45140e40d5c1c20f417f9c3abfb4b93501337fabac2",
	"072_chat_user_state.up.sql":                                           "91b6f98452511eb957858bf75e7e9028071af10e50b5c25d45b9fb975647ad46",
	"073_agent_visibility.down.sql":                                        "cac2941ca224a002a52276e8418c31995124e84f25bfaee74e3b142e57f94f2e",
	"073_agent_visibility.up.sql":                                          "44041e8561608cbc9d161b381032fb95f14d00b7bda65a5e7f86dea3ca6fe2e6",
	"074_delegated_issue_creation.down.sql":                                "c16cfc3e6adfc24852ef56be191a6f4e48c9df17ecd7025888425b94f1b042bf",
	"074_delegated_issue_creation.up.sql":                                  "88bd5fcecb862c0347b3ae0ead7ea72eee29b940177faa8dee86aba25459cd55",
	"075_doc_folders.down.sql":                                             "3accef899431f7cdd7a1030dc3b2756d0b066a11cc16a79d90f4809d83a9c714",
	"075_doc_folders.up.sql":                                               "c8f3eed10ab3e140508bcd9e323c8ff61f392ba975e7d1439883c66f84a1f886",
	"076_issue_view_table_layout.down.sql":                                 "2cfc45390f8f653e2e5c9f900d92b9e782916349f879522b48372c215b379af0",
	"076_issue_view_table_layout.up.sql":                                   "3368a95d351ce22d63608af58941c2988409798c44ce7d2582508d77ddf6cf2a",
	"077_chief_starters_and_checkin.down.sql":                              "40af541bcc83922590a88ba9efe916446c75163bd53e3dd58dad4c078418a629",
	"077_chief_starters_and_checkin.up.sql":                                "354c53369d1b0bdfbb6c248582e9e4922cc9fb669e5e5f1eb8bb5ca65ed5b3af",
	"078_backfill_chief_of_staff.down.sql":                                 "14b65637b62cf9c0ad9fc128fb089f42afd068473646d5b70371f6e00da0b866",
	"078_backfill_chief_of_staff.up.sql":                                   "1d9d2a18257966528c618efbdefb60875f4bd2487bd6a72a505297479bba3cf6",
	"079_workspace_deleted_at.down.sql":                                    "e6e5f3e433a33eae06f4ebc8e2e18d124b7170655cf096d3d586a846a65acc87",
	"079_workspace_deleted_at.up.sql":                                      "81307119a51b0483685a48db8b80fd1625683bf5778c506a4d7615946c692f97",
	"080_chat_assist.down.sql":                                             "53e811d2db66d27d976ad51fd13dd7f699d0fb76c9b6aaff0782de49db7878a5",
	"080_chat_assist.up.sql":                                               "6e9dce45a988efd831e1dd37ad50497368deffd2733d78cfa9f892381d842ff3",
	"081_chat_followup_wakeups.down.sql":                                   "586c6a66fb191aeace4fbd42bcb6bb8987f470b1b89fe938fffd800165f793ef",
	"081_chat_followup_wakeups.up.sql":                                     "0998662736b5ffdca1030094baef4b43baa4d9893203ab5ad4419ede7de8073d",
	"082_user_interface_language.down.sql":                                 "e68390b329d0a00e345c79570dd59d75a2422e391148ceb394c5f91d06c2bafa",
	"082_user_interface_language.up.sql":                                   "abd838ee8fdca2daf46af048bdb6faefc070f51378b0743f5f80d1ee53abc983",
	"083_comment_pins.down.sql":                                            "b5dd53a7edea5bfbc4597c5194f90b9befe0273601070ade648b963cdcdf726f",
	"083_comment_pins.up.sql":                                              "4ca6f643a6a804ca64baff9c12eb4c118b531fdcaa04a726eede9df2552a062b",
	"084_project_archive_subscriptions.down.sql":                           "4406d30f30beed86a4466c05e18b080ffee5b50f3e4809204e36ae9d8cd26a9a",
	"084_project_archive_subscriptions.up.sql":                             "fa237716279928b517c56d92f02d4bdc72c034aab620898257b12ca57e9b3d5b",
	"085_user_timezone.down.sql":                                           "1192b2bf8388a73c28115bc0ea6beed44c13260568eebebd8e17422aaa3779a7",
	"085_user_timezone.up.sql":                                             "e64a9accf1259efb2c99aa9b9d3ea9279cecf817c74ef972a63238d8f70a280f",
	"086_autopilot_run_only.down.sql":                                      "f0cbe74c0f05823f81480b72f612350192ed4880c7656c0afbb8a4905399f57b",
	"086_autopilot_run_only.up.sql":                                        "645a86a37ccb822687a4e7083b21109a1d9e07dc527861f3a32e1a91d2b57893",
	"087_issue_reactions.down.sql":                                         "5eb91ac2a4204a13588eecfa775b016fbb406a1658474f190fa83d3a8f36aa1f",
	"087_issue_reactions.up.sql":                                           "caee1f4e8726bd56eccb5881e84a62e0111a9eafcee4c81e6b322550714b95fc",
	"088_quick_action_visibility_and_project_folders.down.sql":             "de78be5a444daeba147364daf7778463939f887a14227f7b82b9a559e7e3be95",
	"088_quick_action_visibility_and_project_folders.up.sql":               "b82bbc7ab546193c3720139ea0a2ab329ad4f0af89c8286655b86fda7d0bb393",
	"089_chat_pinned_agents.down.sql":                                      "555bc94f641df12e17be7b5e43422bbdced65681c2024e5232be402716598a70",
	"089_chat_pinned_agents.up.sql":                                        "a6bbc86c49b10b84d0a19b8e575f0f812cea59a6ad6995b56cd11fa50af7e6d2",
	"090_issue_collab.down.sql":                                            "bf7e93f5472a4fe1c2b3e38fffe860bcd5428e6374cf519c47375df92372fc65",
	"090_issue_collab.up.sql":                                              "fe1f6b2796f99d079c0f6ed6f12fe6ae9866e47c332562afaf55367f5de2de4a",
	"091_account_deletion.down.sql":                                        "bf283c1079a007c1737b53b08901f34a58b31aa1fdc34cbffa1efa480c0cb3d5",
	"091_account_deletion.up.sql":                                          "bfdd38c46eeb029cadc419536c168639d05933dde698ec1110d3932f133a910c",
	"092_issue_properties.down.sql":                                        "e3d2c0cd580a4a7070574339ecc2fe69a786b1fd6e135df97ae986f87bfe2015",
	"092_issue_properties.up.sql":                                          "20de6249a8ee7fa463b06aa3a1097c6cb8e6de93b692c8b45038cf09d484accb",
	"093_workspace_guests.down.sql":                                        "e67c737354ead7391216ccc4ea2452c074aa0bd61d298b9a426a533e61f675c1",
	"093_workspace_guests.up.sql":                                          "18985a69423aa81be0e9e057a904de6cc73c1c58af8e75cf1a994f3e415be8cf",
	"094_skill_and_agent_prompt_revisions.down.sql":                        "4b51ee9fdca6886f3f94cbf62d06b537a45885989d582447bd249ebac72d132b",
	"094_skill_and_agent_prompt_revisions.up.sql":                          "a5c1a2497ff51bc3f4b9516b590f62b7a514198ba91becc92e60429275931102",
	"095_run_privacy_and_transcript_purge.down.sql":                        "e4c13725bf9e08475e0fa42c2ccfa934fb9248e149ebb18457ad456e303609db",
	"095_run_privacy_and_transcript_purge.up.sql":                          "16a0fcb3638c8f5945d38a0d475c7f5199ffe73fed476c014bc52896e2eef6ea",
	"096_runtime_sharing.down.sql":                                         "e0b71fdc7286c8fd01fb66e498fa8a4f7f44fd61bfada1c4ebe4e09bb5d1ab3d",
	"096_runtime_sharing.up.sql":                                           "a880829741c6cae8833bb7c1c69dc5bed4198ca3965473f8e03f1f5b03e6d325",
	"097_personal_invites.down.sql":                                        "ee49b11cf56c5243ebc5008ff687fc01ab633cc3d20926b00b462e923b8348e4",
	"097_personal_invites.up.sql":                                          "40c9b877c08cc620fdc919692bb1fe83580cb93fef6437aef9c9af38e0caf786",
	"098_agent_shared_members.down.sql":                                    "6ccef0b44c5186943beadf20c3fd7bb3708bba30fc8607e4bdda78821fcbc0be",
	"098_agent_shared_members.up.sql":                                      "9cd301bf8d6dfcc69749bcf5e2be00b934daa76ea2e76e850ab8d96552368250",
	"099_message_issue_drafts.down.sql":                                    "b4f9f6cb4297ee14110e80b50abd9ffd94ca4b80f6843234ab1dd29c694b65aa",
	"099_message_issue_drafts.up.sql":                                      "0c36757460bc30051c842991d980a938a032d2b9ed4ff161502ab706ba37c203",
	"100_mcp_secret_storage.down.sql":                                      "e2aaca865acd4da3d84e744e43607b4d05b31640cf349403bcbf55343aad77e0",
	"100_mcp_secret_storage.up.sql":                                        "36e87eed661e3b674d34f3cd4179927336f2f4ff1b95615a01ad261e7accc8d1",
	"101_mcp_apps.down.sql":                                                "f0eba016c51eba539b2e67f435191993ffc5d1e45a22b3a3012717c0260afdeb",
	"101_mcp_apps.up.sql":                                                  "d3788dc4ac316fb8c43ba56578ad35abee9375fd75d9fe3ec124bff86e3318ac",
	"102_plugin_pages.down.sql":                                            "1643eaf2dd6832bf5b1bda965369630e0eda2d82d7bc51b69ede008aa94ec2f4",
	"102_plugin_pages.up.sql":                                              "23e895807e3e61b04f8299057c306527047707e9aaaea8393006fd6cb07be098",
	"103_im_binding_code_use.down.sql":                                     "243fd8dc36aee8471b3c0c562a22cd40b0d228bdb2262392c3bf45a3e470d880",
	"103_im_binding_code_use.up.sql":                                       "864151fe80042872cbb6c8ce3203a7a68397cea62897b49f614790b37070e436",
	"104_mcp_app_reconnect.down.sql":                                       "36bec3b8e963ba809779b7286ef1723f0d98293c24bcf988d41242a6e1c5ff3c",
	"104_mcp_app_reconnect.up.sql":                                         "60e5cbacae1b89e0fe72076f3754410e4fa781c741dddbc5e31cca6dcdf65e6e",
	"105_plugin_data_key_order.down.sql":                                   "6a8dd43c3476eb932f0c15675617185830b80cafd9d691d25044da07564bca95",
	"105_plugin_data_key_order.up.sql":                                     "69ac03f645f6773fcbb0d7ab0ba442c8660147a64f66e8b32b2797c4ab87ff66",
	"106_mcp_team_reconnect_notice.down.sql":                               "63bd5133f4a282db080bee2bb57ffe4fd4f15e7470a3f033ac766a8cab4e6ea4",
	"106_mcp_team_reconnect_notice.up.sql":                                 "ee4f670e759d3373ca5b340e4339a06ea676e7f415d20381508bd0a172c5c603",
	"107_issue_done_checks.down.sql":                                       "d86636dad849c2f59d217529d0bac660d743e89c200807f6f8bc13411aa6e37d",
	"107_issue_done_checks.up.sql":                                         "5a9f4b58576288c738c400ca2a29352ede0555cff8b538cb83bd5f6d92ac0d54",
	"108_run_evidence.down.sql":                                            "d589fafa393ab058bcb8ebc695faab4df315ef628e0eff6c35e5ecbbf1912ef5",
	"108_run_evidence.up.sql":                                              "2299ae0518df568a637941f3de9650418aebf1d50e503c026f001406faa25448",
	"109_agent_issue_completion.down.sql":                                  "039e66cad8331062b39ffeba0398b407d4ab530d0a26640edf77a97266ecd453",
	"109_agent_issue_completion.up.sql":                                    "50a70b7de917eeff690d7d3139af421dbd903000315a67c444dbe39f9dcf3ffc",
	"110_pending_issue_completion.down.sql":                                "718ce0052b30c684496283918f79380832feadd3db01b2c27895f9ddc3af1324",
	"110_pending_issue_completion.up.sql":                                  "14f7fecc1616c0c10f9ae113817275eaa34e9e10601d35faa44715fb78282e14",
	"111_run_origin_user.down.sql":                                         "1eac49caea8f5a8157b35276ac5c58383c698f342f8e5e3a644098ed9b31245c",
	"111_run_origin_user.up.sql":                                           "ba3517c805f3ec21f58422425651b2e9afc6aa1a4fc5e5808af37374413dd3a7",
	"112_session_oidc_id_token.down.sql":                                   "1e2f7644dcb818e95c9d0d5a4dc5bafcc7b6f61c7f3c4a96fa1dadbbb896330e",
	"112_session_oidc_id_token.up.sql":                                     "72020371e379709a31f1eb83dfb71c9792728d843806620b81e63e390c8fe70d",
}
