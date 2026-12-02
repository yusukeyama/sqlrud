package integration

import (
	"database/sql"
	"strings"
	"testing"
)

// table is a fixture table with the statement that creates it on each database.
type table struct {
	// name is the table name as the model's TableName returns it.
	name     string
	mysql    string
	postgres string
}

// backticks rewrites double-quoted identifiers the MySQL way, so the reserved-word tables below
// can be written as raw strings.
func backticks(statement string) string {
	return strings.ReplaceAll(statement, `"`, "`")
}

// user is the model most tests work on.
type user struct {
	ID       int64          `db:"id,auto_increment,primary_key"`
	Name     string         `db:"name"`
	Email    string         `db:"email"`
	Age      int            `db:"age"`
	Nickname sql.NullString `db:"nickname"`
}

func (user) TableName() string {
	return "users"
}

var usersTable = table{
	name: "users",
	mysql: `CREATE TABLE users (
		id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
		name VARCHAR(255) NOT NULL,
		email VARCHAR(255) NOT NULL UNIQUE,
		age INT NOT NULL,
		nickname VARCHAR(255) NULL
	)`,
	postgres: `CREATE TABLE users (
		id BIGSERIAL PRIMARY KEY,
		name TEXT NOT NULL,
		email TEXT NOT NULL UNIQUE,
		age INTEGER NOT NULL,
		nickname TEXT
	)`,
}

func newUser(name string) user {
	return user{Name: name, Email: name + "@example.com", Age: 20}
}

func nickname(value string) sql.NullString {
	return sql.NullString{String: value, Valid: true}
}

// seedUsers inserts alice (20), bob (30), carol (30), and dave (40), in that order.
// alice and carol have a nickname; carol and dave use an example.org address.
// Names are lowercase ASCII so that every collation compares and sorts them the same way.
func seedUsers(t *testing.T, db *testDB) []user {
	t.Helper()

	users := []user{
		{Name: "alice", Email: "alice@example.com", Age: 20, Nickname: nickname("al")},
		{Name: "bob", Email: "bob@example.com", Age: 30},
		{Name: "carol", Email: "carol@example.org", Age: 30, Nickname: nickname("cc")},
		{Name: "dave", Email: "dave@example.org", Age: 40},
	}
	for index := range users {
		if err := db.client.Create(db.ctx, &users[index]); err != nil {
			t.Fatalf("failed to seed %s: %v", users[index].Name, err)
		}
	}
	return users
}

// post belongs to a user. The raw query tests join it.
type post struct {
	ID     int64  `db:"id,auto_increment,primary_key"`
	UserID int64  `db:"user_id"`
	Title  string `db:"title"`
}

func (post) TableName() string {
	return "posts"
}

var postsTable = table{
	name: "posts",
	mysql: `CREATE TABLE posts (
		id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
		user_id BIGINT NOT NULL,
		title VARCHAR(255) NOT NULL
	)`,
	postgres: `CREATE TABLE posts (
		id BIGSERIAL PRIMARY KEY,
		user_id BIGINT NOT NULL,
		title TEXT NOT NULL
	)`,
}

// membership has a composite primary key.
type membership struct {
	OrgID  int64  `db:"org_id,primary_key"`
	UserID int64  `db:"user_id,primary_key"`
	Role   string `db:"role"`
}

func (membership) TableName() string {
	return "memberships"
}

var membershipsTable = table{
	name: "memberships",
	mysql: `CREATE TABLE memberships (
		org_id BIGINT NOT NULL,
		user_id BIGINT NOT NULL,
		role VARCHAR(255) NOT NULL,
		PRIMARY KEY (org_id, user_id)
	)`,
	postgres: `CREATE TABLE memberships (
		org_id BIGINT NOT NULL,
		user_id BIGINT NOT NULL,
		role TEXT NOT NULL,
		PRIMARY KEY (org_id, user_id)
	)`,
}

// article uses the tags that keep a field out of some writes. Every column sqlrud is expected to
// leave alone has a database default, so a default that shows up proves the column was not written.
type article struct {
	ID        int64  `db:"id,primary_key"`
	Title     string `db:"title"`
	CreatedBy string `db:"created_by,createonly"`
	UpdatedBy string `db:"updated_by,updateonly"`
	Revision  int    `db:"revision,readonly"`
	Summary   string `db:"summary,omitempty"`
}

func (article) TableName() string {
	return "articles"
}

var articlesTable = table{
	name: "articles",
	mysql: `CREATE TABLE articles (
		id BIGINT NOT NULL PRIMARY KEY,
		title VARCHAR(255) NOT NULL,
		created_by VARCHAR(255) NOT NULL,
		updated_by VARCHAR(255) NOT NULL DEFAULT 'nobody',
		revision INT NOT NULL DEFAULT 7,
		summary VARCHAR(255) NOT NULL DEFAULT 'none'
	)`,
	postgres: `CREATE TABLE articles (
		id BIGINT PRIMARY KEY,
		title TEXT NOT NULL,
		created_by TEXT NOT NULL,
		updated_by TEXT NOT NULL DEFAULT 'nobody',
		revision INTEGER NOT NULL DEFAULT 7,
		summary TEXT NOT NULL DEFAULT 'none'
	)`,
}

// label has nothing but its primary key, so an upsert has no column to update.
type label struct {
	Name string `db:"name,primary_key"`
}

func (label) TableName() string {
	return "labels"
}

var labelsTable = table{
	name:     "labels",
	mysql:    `CREATE TABLE labels (name VARCHAR(255) NOT NULL PRIMARY KEY)`,
	postgres: `CREATE TABLE labels (name TEXT PRIMARY KEY)`,
}

// document has a key the database generates that is not an integer. Only PostgreSQL can hand
// such a key back, through RETURNING.
type document struct {
	ID    string `db:"id,auto_increment,primary_key"`
	Title string `db:"title"`
}

func (document) TableName() string {
	return "documents"
}

var documentsTable = table{
	name: "documents",
	postgres: `CREATE TABLE documents (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		title TEXT NOT NULL
	)`,
}

// profile has one column for each way the README suggests to model a nullable column.
type profile struct {
	ID        int64           `db:"id,auto_increment,primary_key"`
	Bio       sql.NullString  `db:"bio"`
	Age       sql.Null[int64] `db:"age"`
	Active    *bool           `db:"active"`
	BirthDate sql.NullTime    `db:"birth_date"`
}

func (profile) TableName() string {
	return "profiles"
}

var profilesTable = table{
	name: "profiles",
	mysql: `CREATE TABLE profiles (
		id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
		bio VARCHAR(255) NULL,
		age BIGINT NULL,
		active BOOLEAN NULL,
		birth_date DATETIME NULL
	)`,
	postgres: `CREATE TABLE profiles (
		id BIGSERIAL PRIMARY KEY,
		bio TEXT,
		age BIGINT,
		active BOOLEAN,
		birth_date TIMESTAMPTZ
	)`,
}

// reservedWordOrder names its table and its columns after reserved words, so every statement on
// it is valid only because sqlrud quotes identifiers.
type reservedWordOrder struct {
	Select int64  `db:"select,auto_increment,primary_key"` // reserved in both databases
	Order  int    `db:"order"`                             // reserved in both databases
	Group  string `db:"group"`                             // reserved in both databases
	User   string `db:"user"`                              // reserved in PostgreSQL
	Key    string `db:"key"`                               // reserved in MySQL
	// PostgreSQL folds unquoted names to lower case, so a mixed-case column needs quoting too.
	CamelCase string `db:"camelCase"`
}

func (reservedWordOrder) TableName() string {
	return "order"
}

var reservedWordOrdersTable = table{
	name: "order",
	mysql: backticks(`CREATE TABLE "order" (
		"select" BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
		"order" INT NOT NULL,
		"group" VARCHAR(255) NOT NULL,
		"user" VARCHAR(255) NOT NULL,
		"key" VARCHAR(255) NOT NULL,
		"camelCase" VARCHAR(255) NOT NULL
	)`),
	postgres: `CREATE TABLE "order" (
		"select" BIGSERIAL PRIMARY KEY,
		"order" INTEGER NOT NULL,
		"group" TEXT NOT NULL,
		"user" TEXT NOT NULL,
		"key" TEXT NOT NULL,
		"camelCase" TEXT NOT NULL
	)`,
}

// reservedWordGroup has a composite primary key made of reserved words.
type reservedWordGroup struct {
	From  int64 `db:"from,primary_key"`
	To    int64 `db:"to,primary_key"`
	Limit int   `db:"limit"`
}

func (reservedWordGroup) TableName() string {
	return "group"
}

var reservedWordGroupsTable = table{
	name: "group",
	mysql: backticks(`CREATE TABLE "group" (
		"from" BIGINT NOT NULL,
		"to" BIGINT NOT NULL,
		"limit" INT NOT NULL,
		PRIMARY KEY ("from", "to")
	)`),
	postgres: `CREATE TABLE "group" (
		"from" BIGINT NOT NULL,
		"to" BIGINT NOT NULL,
		"limit" INTEGER NOT NULL,
		PRIMARY KEY ("from", "to")
	)`,
}

// qualifiedSchema holds qualifiedUser's table. It is a schema on PostgreSQL and a database on MySQL.
const qualifiedSchema = "sqlrud_test_app"

// qualifiedUser lives outside the schema the connection defaults to.
type qualifiedUser struct {
	ID   int64  `db:"id,auto_increment,primary_key"`
	Name string `db:"name"`
}

func (qualifiedUser) TableName() string {
	return qualifiedSchema + ".users"
}

var qualifiedUsersTable = table{
	name: qualifiedSchema + ".users",
	mysql: `CREATE TABLE ` + qualifiedSchema + `.users (
		id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
		name VARCHAR(255) NOT NULL
	)`,
	postgres: `CREATE TABLE ` + qualifiedSchema + `.users (
		id BIGSERIAL PRIMARY KEY,
		name TEXT NOT NULL
	)`,
}
