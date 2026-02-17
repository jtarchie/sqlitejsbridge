# sqlitejsbridge

Register JavaScript/TypeScript functions as SQLite custom functions using
[goja](https://github.com/dop251/goja) and
[modernc.org/sqlite](https://modernc.org/sqlite). Write your SQL functions in
TypeScript with full type safety, then call them directly from SQL queries.

## Getting Started

Install the package:

```bash
go get github.com/jtarchie/sqlitejsbridge
```

Create a TypeScript file with your functions:

```typescript
// functions.ts
export function slugify(text: string): string {
  return text.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "");
}

export function validate_email(email: string): boolean {
  return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email);
}

// Aggregate functions use {init, step, done}
export const concat_agg = {
  init: "",
  step: (acc: string, val: string) => acc ? `${acc}, ${val}` : val,
  done: (acc: string) => acc,
};

// Mark non-deterministic functions
export function random(): number {
  return Math.random();
}

export const nondeterministic = { random };
```

Register your functions before opening any database connections:

```go
package main

import (
    "database/sql"
    _ "embed"
    "log"
    
    "github.com/jtarchie/sqlitejsbridge"
    _ "modernc.org/sqlite"
)

//go:embed functions.ts
var functions string

func main() {
    // Register functions BEFORE sql.Open
    if _, err := sqlitejsbridge.Register(functions); err != nil {
        log.Fatal(err)
    }
    
    db, err := sql.Open("sqlite", ":memory:")
    if err != nil {
        log.Fatal(err)
    }
    defer db.Close()
    
    // Use your functions in SQL
    var slug string
    db.QueryRow("SELECT slugify(?)", "Hello World!").Scan(&slug)
    // slug = "hello-world"
}
```

### Options

Add a prefix to all registered functions:

```go
sqlitejsbridge.Register(functions, sqlitejsbridge.WithPrefix("js_"))
// Now use: SELECT js_slugify(...)
```

## License

MIT
