package database

import (
	"database/sql"
	"fmt"
	"log"
	"os"
)

// MediaDBPath is a database generated from genMusicSQLiteDB
var MediaDBPath = "./media.db"
var MediaDB *sql.DB

func init() {
	var err error
	if _, err = os.Stat(MediaDBPath); os.IsNotExist(err) {
		// create new database
		return
	}
	MediaDB, err = sql.Open("sqlite3", MediaDBPath)
	checkErrPanic(err)
}

// openDB returns an opened sqlite3 database
func openDB(DatabasePath string) *sql.DB {
	database, err := sql.Open("sqlite3", DatabasePath)
	checkErrPanic(err)
	return database
}

// GetMaxID returns the highest track ID, or 0 if there are no local tracks available
func GetMaxID() int {
	if MediaDB == nil {
		return 0
	}

	var maxID int
	if err := MediaDB.QueryRow("SELECT COALESCE(MAX(ROWID), 0) FROM music").Scan(&maxID); err != nil {
		log.Println("[error] could not read media database:", err)
		return 0
	}
	return maxID
}

// Aggressively fail on error
func checkErrPanic(err error) {
	if err != nil {
		panic(err)
	}
}

func Close(database *sql.DB) {
	if database != nil {
		checkErrPanic(database.Close())
	} else {
		fmt.Println("Tried closing nil DB")
	}
}
