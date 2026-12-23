package database

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	_ "github.com/mattn/go-sqlite3"
)

// DefaultMediaDBPath is a database generated from genMusicSQLiteDB
const DefaultMediaDBPath = "./media.db"

// ConfigDB holds the configuration for each server, available after Open.
var ConfigDB *sql.DB

// MediaDB holds the local tracks. It's nil if there are none available.
var MediaDB *sql.DB

// Open opens the configuration database inside of dir, creating both as necessary.
func Open(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}

	path := filepath.Join(dir, "config.db")
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return err
	}
	if err := prepareConfigDB(db); err != nil {
		return errors.Join(fmt.Errorf("could not open %s: %w", path, err), db.Close())
	}
	ConfigDB = db
	return nil
}

// OpenMedia opens the database of local tracks. Without a usable one the bot can still play URLs, so problems are
// only logged.
func OpenMedia(path string) {
	if _, err := os.Stat(path); err != nil {
		log.Println("No local tracks available:", err)
		return
	}

	db, err := sql.Open("sqlite3", path)
	if err == nil {
		var count int
		err = db.QueryRow("SELECT COUNT(*) FROM music").Scan(&count)
		if err == nil {
			log.Printf("Loaded %d local tracks from %s\n", count, path)
			MediaDB = db
			return
		}
		err = errors.Join(err, db.Close())
	}
	log.Printf("No local tracks available, %s is not usable: %v\n", path, err)
}

// Close closes all databases.
func Close() {
	for _, db := range []*sql.DB{ConfigDB, MediaDB} {
		if db == nil {
			continue
		}
		if err := db.Close(); err != nil {
			log.Println("[error] closing database:", err)
		}
	}
}
