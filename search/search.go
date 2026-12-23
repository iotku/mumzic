package search

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/iotku/mumzic/database"
)

// MaxResults is the most tracks returned by FindArtistTitle
const MaxResults = 25

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// GetRandomTrackIDs asks the database for up to amount random IDs, there are none if no local tracks are available.
func GetRandomTrackIDs(amount int) ([]int, error) {
	if database.MediaDB == nil {
		return nil, nil
	}

	rows, err := database.MediaDB.Query("SELECT ROWID FROM music ORDER BY random() LIMIT ?", amount)
	if err != nil {
		return nil, fmt.Errorf("media database: %w", err)
	}
	defer rows.Close()

	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("media database: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("media database: %w", err)
	}
	return ids, nil
}

// GetTrackById returns the "Human" friendly output and raw path of a track by its ID. Both are empty if there is no
// such track.
func GetTrackById(trackID int) (human, path string, err error) {
	if database.MediaDB == nil {
		return "", "", nil
	}

	var artist, title string
	err = database.MediaDB.QueryRow("SELECT path, artist, title FROM music WHERE ROWID = ?", trackID).Scan(&path, &artist, &title)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	} else if err != nil {
		return "", "", fmt.Errorf("media database: %w", err)
	}
	return artist + " - " + title, path, nil
}

// FindArtistTitle returns descriptions of the local tracks matching query. hasMore is true if there were more than
// MaxResults.
func FindArtistTitle(query string) (results []string, hasMore bool, err error) {
	if database.MediaDB == nil {
		return nil, false, nil
	}

	rows, err := database.MediaDB.Query(`SELECT ROWID, artist, title, album FROM music
		WHERE (artist || ' ' || title) LIKE ? ESCAPE '\'
		ORDER BY artist, album, ROWID LIMIT ?`, "%"+likeEscaper.Replace(query)+"%", MaxResults+1)
	if err != nil {
		return nil, false, fmt.Errorf("media database: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		if len(results) == MaxResults {
			return results, true, nil
		}
		var rowID int
		var artist, title, album string
		if err := rows.Scan(&rowID, &artist, &title, &album); err != nil {
			return nil, false, fmt.Errorf("media database: %w", err)
		}
		results = append(results, fmt.Sprintf("#%d | %s - %s (%s)", rowID, artist, title, album))
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("media database: %w", err)
	}
	return results, false, nil
}
