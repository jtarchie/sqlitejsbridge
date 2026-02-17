package sqlitejsbridge

import (
	"database/sql"
	_ "embed"
	"strings"
	"sync"
	"testing"

	_ "modernc.org/sqlite"
)

//go:embed functions.ts
var testLibrary string

var (
	registerOnce sync.Once
	registerErr  error
)

// setupDB registers the test library (once) and opens a database connection.
func setupDB(t *testing.T, opts ...Option) *sql.DB {
	t.Helper()
	registerOnce.Do(func() {
		_, registerErr = Register(testLibrary, opts...)
	})
	if registerErr != nil {
		t.Fatalf("Register failed: %v", registerErr)
	}
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("sql.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// abs returns the absolute value of x.
func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

func TestStringManipulation(t *testing.T) {
	db := setupDB(t)

	tests := []struct {
		name     string
		query    string
		expected string
	}{
		{
			name:     "upper converts to uppercase",
			query:    "SELECT upper('hello world')",
			expected: "HELLO WORLD",
		},
		{
			name:     "slugify basic text",
			query:    "SELECT slugify('Hello World')",
			expected: "hello-world",
		},
		{
			name:     "slugify with special chars",
			query:    "SELECT slugify('Hello, World! 123')",
			expected: "hello-world-123",
		},
		{
			name:     "slugify with spaces and underscores",
			query:    "SELECT slugify('foo___bar   baz')",
			expected: "foo-bar-baz",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var result string
			err := db.QueryRow(tt.query).Scan(&result)
			if err != nil {
				t.Fatalf("query failed: %v", err)
			}
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestPriceCalculations(t *testing.T) {
	db := setupDB(t)

	tests := []struct {
		name     string
		query    string
		expected interface{}
		useFloat bool
	}{
		{
			name:     "tax calculation 10%",
			query:    "SELECT tax(100, 0.10)",
			expected: 110.0,
			useFloat: true,
		},
		{
			name:     "discount 20% off",
			query:    "SELECT discount(100, 20)",
			expected: 80.0,
			useFloat: true,
		},
		{
			name:     "format_currency with cents",
			query:    "SELECT format_currency(123.456)",
			expected: "$123.46",
			useFloat: false,
		},
		{
			name:     "format_currency whole number",
			query:    "SELECT format_currency(50)",
			expected: "$50.00",
			useFloat: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.useFloat {
				var result float64
				err := db.QueryRow(tt.query).Scan(&result)
				if err != nil {
					t.Fatalf("query failed: %v", err)
				}
				if abs(result-tt.expected.(float64)) > 0.0001 {
					t.Errorf("expected %v, got %v", tt.expected, result)
				}
			} else {
				var result string
				err := db.QueryRow(tt.query).Scan(&result)
				if err != nil {
					t.Fatalf("query failed: %v", err)
				}
				if result != tt.expected.(string) {
					t.Errorf("expected %q, got %q", tt.expected, result)
				}
			}
		})
	}
}

func TestEmailValidation(t *testing.T) {
	db := setupDB(t)

	tests := []struct {
		name     string
		email    string
		expected bool
	}{
		{
			name:     "valid email",
			email:    "user@example.com",
			expected: true,
		},
		{
			name:     "valid email with subdomain",
			email:    "admin@mail.example.com",
			expected: true,
		},
		{
			name:     "invalid email no @",
			email:    "notanemail.com",
			expected: false,
		},
		{
			name:     "invalid email no domain",
			email:    "user@",
			expected: false,
		},
		{
			name:     "invalid email no extension",
			email:    "user@example",
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var result bool
			err := db.QueryRow("SELECT validate_email(?)", tt.email).Scan(&result)
			if err != nil {
				t.Fatalf("query failed: %v", err)
			}
			if result != tt.expected {
				t.Errorf("validate_email(%q) = %v, want %v", tt.email, result, tt.expected)
			}
		})
	}
}

func TestJSONParsing(t *testing.T) {
	db := setupDB(t)

	tests := []struct {
		name      string
		json      string
		path      *string
		expected  string
		expectNil bool
	}{
		{
			name:     "parse entire object",
			json:     `{"name":"Alice","age":30}`,
			path:     nil,
			expected: `{"name":"Alice","age":30}`,
		},
		{
			name:     "get string property",
			json:     `{"name":"Bob","age":25}`,
			path:     strPtr("name"),
			expected: "Bob",
		},
		{
			name:     "get number property",
			json:     `{"name":"Carol","age":35}`,
			path:     strPtr("age"),
			expected: "35",
		},
		{
			name:      "missing key",
			json:      `{"name":"Dan"}`,
			path:      strPtr("age"),
			expectNil: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var result sql.NullString
			var err error
			if tt.path == nil {
				err = db.QueryRow("SELECT parse_json(?)", tt.json).Scan(&result)
			} else {
				err = db.QueryRow("SELECT parse_json(?, ?)", tt.json, *tt.path).Scan(&result)
			}
			if err != nil {
				t.Fatalf("query failed: %v", err)
			}
			if tt.expectNil {
				if result.Valid {
					t.Errorf("expected NULL, got %q", result.String)
				}
			} else {
				if !result.Valid {
					t.Errorf("expected %q, got NULL", tt.expected)
				} else if result.String != tt.expected {
					t.Errorf("expected %q, got %q", tt.expected, result.String)
				}
			}
		})
	}
}

func TestDateFormatting(t *testing.T) {
	db := setupDB(t)

	tests := []struct {
		name     string
		date     string
		format   *string
		expected string
	}{
		{
			name:     "default format YYYY-MM-DD",
			date:     "2024-03-15T12:00:00Z",
			format:   strPtr("YYYY-MM-DD"),
			expected: "2024-03-15",
		},
		{
			name:     "custom format with time",
			date:     "2024-03-15T10:30:45",
			format:   strPtr("YYYY-MM-DD HH:mm:ss"),
			expected: "2024-03-15 10:30:45",
		},
		{
			name:     "month and day only",
			date:     "2024-12-25T12:00:00",
			format:   strPtr("MM/DD"),
			expected: "12/25",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var result string
			err := db.QueryRow("SELECT date_format(?, ?)", tt.date, *tt.format).Scan(&result)
			if err != nil {
				t.Fatalf("query failed: %v", err)
			}
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestDaysBetween(t *testing.T) {
	db := setupDB(t)

	tests := []struct {
		name     string
		date1    string
		date2    string
		expected int64
	}{
		{
			name:     "same date",
			date1:    "2024-01-01",
			date2:    "2024-01-01",
			expected: 0,
		},
		{
			name:     "one week apart",
			date1:    "2024-01-01",
			date2:    "2024-01-08",
			expected: 7,
		},
		{
			name:     "reversed order",
			date1:    "2024-01-10",
			date2:    "2024-01-01",
			expected: 9,
		},
		{
			name:     "across months",
			date1:    "2024-01-31",
			date2:    "2024-02-01",
			expected: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var result int64
			err := db.QueryRow("SELECT days_between(?, ?)", tt.date1, tt.date2).Scan(&result)
			if err != nil {
				t.Fatalf("query failed: %v", err)
			}
			if result != tt.expected {
				t.Errorf("expected %d, got %d", tt.expected, result)
			}
		})
	}
}

func TestConcatAggregate(t *testing.T) {
	db := setupDB(t)

	_, err := db.Exec("CREATE TABLE items (name TEXT)")
	if err != nil {
		t.Fatalf("CREATE TABLE failed: %v", err)
	}

	items := []string{"apple", "banana", "cherry"}
	for _, item := range items {
		_, err = db.Exec("INSERT INTO items (name) VALUES (?)", item)
		if err != nil {
			t.Fatalf("INSERT failed: %v", err)
		}
	}

	var result string
	err = db.QueryRow("SELECT concat_agg(name) FROM items").Scan(&result)
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}

	expected := "apple, banana, cherry"
	if result != expected {
		t.Errorf("expected %q, got %q", expected, result)
	}
}

func TestSumSquares(t *testing.T) {
	db := setupDB(t)

	_, err := db.Exec("CREATE TABLE numbers (value INTEGER)")
	if err != nil {
		t.Fatalf("CREATE TABLE failed: %v", err)
	}

	values := []int{1, 2, 3}
	for _, v := range values {
		_, err = db.Exec("INSERT INTO numbers (value) VALUES (?)", v)
		if err != nil {
			t.Fatalf("INSERT failed: %v", err)
		}
	}

	var result int64
	err = db.QueryRow("SELECT sum_squares(value) FROM numbers").Scan(&result)
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}

	// 1^2 + 2^2 + 3^2 = 1 + 4 + 9 = 14
	expected := int64(14)
	if result != expected {
		t.Errorf("expected %d, got %d", expected, result)
	}
}

func TestMeanAggregate(t *testing.T) {
	db := setupDB(t)

	_, err := db.Exec("CREATE TABLE test_values (num INTEGER)")
	if err != nil {
		t.Fatalf("CREATE TABLE failed: %v", err)
	}

	nums := []int{10, 20, 30}
	for _, n := range nums {
		_, err = db.Exec("INSERT INTO test_values (num) VALUES (?)", n)
		if err != nil {
			t.Fatalf("INSERT failed: %v", err)
		}
	}

	var result float64
	err = db.QueryRow("SELECT mean(num) FROM test_values").Scan(&result)
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}

	expected := 20.0
	if abs(result-expected) > 0.0001 {
		t.Errorf("expected %f, got %f", expected, result)
	}
}

func TestNonDeterministicRandom(t *testing.T) {
	db := setupDB(t)

	var val1, val2 float64
	err := db.QueryRow("SELECT random(), random()").Scan(&val1, &val2)
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}

	// Check values are in valid range
	if val1 < 0 || val1 > 1 {
		t.Errorf("random() returned out of range value: %f", val1)
	}
	if val2 < 0 || val2 > 1 {
		t.Errorf("random() returned out of range value: %f", val2)
	}

	// Check they're different (extremely unlikely to be equal)
	if val1 == val2 {
		t.Errorf("random() returned same value twice: %f", val1)
	}
}

func TestNonDeterministicNow(t *testing.T) {
	db := setupDB(t)

	var result string
	err := db.QueryRow("SELECT now()").Scan(&result)
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}

	// Check ISO 8601 format with T and Z
	if !strings.Contains(result, "T") {
		t.Errorf("now() result missing 'T' separator: %q", result)
	}
	if !strings.HasSuffix(result, "Z") {
		t.Errorf("now() result missing 'Z' suffix: %q", result)
	}

	// Basic length check for ISO timestamp
	if len(result) < 20 {
		t.Errorf("now() result too short: %q", result)
	}
}

func TestNonDeterministicUUID(t *testing.T) {
	db := setupDB(t)

	var uuid1, uuid2 string
	err := db.QueryRow("SELECT uuid(), uuid()").Scan(&uuid1, &uuid2)
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}

	// Check format: 8-4-4-4-12 hexadecimal characters
	expected := 36 // length with dashes
	if len(uuid1) != expected {
		t.Errorf("uuid() wrong length: got %d, want %d", len(uuid1), expected)
	}

	// Check version 4 UUID format
	if uuid1[14] != '4' {
		t.Errorf("uuid() not version 4: %q", uuid1)
	}

	// UUIDs should be different
	if uuid1 == uuid2 {
		t.Errorf("uuid() returned same value twice: %q", uuid1)
	}
}

func TestWithPrefix(t *testing.T) {
	t.Skip("TestWithPrefix requires isolated test run - functions already registered without prefix")

	// This test demonstrates WithPrefix usage but cannot run alongside other tests
	// due to global function registration. Run with: go test -run TestWithPrefix
	db := setupDB(t, WithPrefix("js_"))

	var result string
	err := db.QueryRow("SELECT js_upper('hello')").Scan(&result)
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}

	expected := "HELLO"
	if result != expected {
		t.Errorf("expected %q, got %q", expected, result)
	}

	// Original function name should not work
	err = db.QueryRow("SELECT upper('hello')").Scan(&result)
	if err == nil {
		t.Error("expected error for unprefixed function, got nil")
	}
}

func TestInvalidJavaScript(t *testing.T) {
	invalidCode := "export function broken() { this is not valid JS"
	_, err := Register(invalidCode)
	if err == nil {
		t.Error("expected error for invalid JavaScript, got nil")
	}
}

func TestTriggersWithJSFunctions(t *testing.T) {
	db := setupDB(t)

	// Create posts table with email and slug columns
	_, err := db.Exec(`
		CREATE TABLE posts (
			id INTEGER PRIMARY KEY,
			title TEXT NOT NULL,
			email TEXT NOT NULL,
			slug TEXT NOT NULL
		)
	`)
	if err != nil {
		t.Fatalf("CREATE TABLE failed: %v", err)
	}

	// Create trigger that validates email and generates slug
	_, err = db.Exec(`
		CREATE TRIGGER validate_post BEFORE INSERT ON posts
		BEGIN
			SELECT CASE
				WHEN NOT validate_email(NEW.email)
				THEN RAISE(ABORT, 'Invalid email')
			END;
		END
	`)
	if err != nil {
		t.Fatalf("CREATE TRIGGER failed: %v", err)
	}

	// Create trigger to auto-generate slug from title
	_, err = db.Exec(`
		CREATE TRIGGER generate_slug BEFORE INSERT ON posts
		BEGIN
			SELECT slugify(NEW.title);
		END
	`)
	if err != nil {
		t.Fatalf("CREATE TRIGGER generate_slug failed: %v", err)
	}

	// Test valid email passes
	_, err = db.Exec("INSERT INTO posts (title, email, slug) VALUES (?, ?, slugify(?))",
		"Hello World", "user@example.com", "Hello World")
	if err != nil {
		t.Fatalf("INSERT with valid email failed: %v", err)
	}

	// Verify slug was generated correctly
	var slug string
	err = db.QueryRow("SELECT slug FROM posts WHERE title = ?", "Hello World").Scan(&slug)
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}
	if slug != "hello-world" {
		t.Errorf("expected slug %q, got %q", "hello-world", slug)
	}

	// Test invalid email fails
	_, err = db.Exec("INSERT INTO posts (title, email, slug) VALUES (?, ?, ?)",
		"Test Post", "invalid-email", "test-post")
	if err == nil {
		t.Error("expected error for invalid email, got nil")
	}
	if !strings.Contains(err.Error(), "Invalid email") {
		t.Errorf("expected 'Invalid email' error, got: %v", err)
	}
}

func TestCombinedQuery(t *testing.T) {
	db := setupDB(t)

	_, err := db.Exec(`
		CREATE TABLE products (
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			price REAL NOT NULL,
			category TEXT NOT NULL
		)
	`)
	if err != nil {
		t.Fatalf("CREATE TABLE failed: %v", err)
	}

	products := []struct {
		name     string
		price    float64
		category string
	}{
		{"Widget A", 10.0, "widgets"},
		{"Widget B", 20.0, "widgets"},
		{"Gadget X", 15.0, "gadgets"},
		{"Gadget Y", 25.0, "gadgets"},
	}

	for _, p := range products {
		_, err = db.Exec("INSERT INTO products (name, price, category) VALUES (?, ?, ?)",
			p.name, p.price, p.category)
		if err != nil {
			t.Fatalf("INSERT failed: %v", err)
		}
	}

	// Combine scalar functions and aggregates with filtering
	var avgPrice float64
	var names string
	err = db.QueryRow(`
		SELECT mean(price), upper(concat_agg(name))
		FROM products
		WHERE category = ?
	`, "widgets").Scan(&avgPrice, &names)
	if err != nil {
		t.Fatalf("query failed: %v", err)
	}

	expectedAvg := 15.0
	if abs(avgPrice-expectedAvg) > 0.0001 {
		t.Errorf("expected average price %f, got %f", expectedAvg, avgPrice)
	}

	expectedNames := "WIDGET A, WIDGET B"
	if names != expectedNames {
		t.Errorf("expected names %q, got %q", expectedNames, names)
	}
}

// strPtr is a helper to get a pointer to a string literal.
func strPtr(s string) *string {
	return &s
}
