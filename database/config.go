package database

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
)

type Config struct {
	Volume   float32 // Volume level for audio playback
	Prefix   string  // Prefix for commands in channel chat
	Channel  string  // Channel the bot is occupying or last occupied, see ChannelPath
	Hostname string  // Hostname of connected server
	SongDB   string  // Path to the database of local tracks
	MaxLines int     // Most lines you want to output to the screen before more/less
}

// prepareConfigDB brings a new, empty or outdated configuration database up to the current schema.
func prepareConfigDB(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS "config" (
			"Hostname" TEXT NOT NULL,
			"VolumeLevel" REAL NOT NULL,
			"LastChannel" TEXT NOT NULL,
			"CmdPrefix" TEXT NOT NULL,
			"SongDB" TEXT NOT NULL,
			"MaxLines" INTEGER NOT NULL DEFAULT 5
		)`)
	if err != nil {
		return err
	}

	// Old database schemas didn't have the MaxLines column, so add one.
	var hasMaxLines bool
	err = db.QueryRow(`SELECT COUNT(*) > 0 FROM pragma_table_info('config') WHERE name = 'MaxLines' COLLATE NOCASE`).Scan(&hasMaxLines)
	if err != nil || hasMaxLines {
		return err
	}
	if _, err := db.Exec(`ALTER TABLE config ADD COLUMN MaxLines INTEGER DEFAULT 5`); err != nil {
		return err
	}
	log.Println("Config Migration: Added MaxLines column to config.")
	return nil
}

// LoadConfig returns the configuration for hostname, creating a default one for servers we haven't seen before.
func LoadConfig(hostname string) (*Config, error) {
	config := Config{Hostname: hostname}
	row := ConfigDB.QueryRow("SELECT VolumeLevel, LastChannel, CmdPrefix, SongDB, MaxLines FROM config WHERE Hostname = ?", hostname)
	err := row.Scan(&config.Volume, &config.Channel, &config.Prefix, &config.SongDB, &config.MaxLines)
	if err == nil {
		return &config, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("loading config: %w", err)
	}

	config = Config{
		Volume:   0.3,
		Prefix:   "!",
		Hostname: hostname,
		SongDB:   DefaultMediaDBPath,
		MaxLines: 5,
	}
	_, err = ConfigDB.Exec("INSERT INTO config (Hostname, VolumeLevel, LastChannel, CmdPrefix, SongDB, MaxLines) VALUES (?, ?, ?, ?, ?, ?)",
		config.Hostname, config.Volume, config.Channel, config.Prefix, config.SongDB, config.MaxLines)
	if err != nil {
		return nil, fmt.Errorf("creating config: %w", err)
	}
	return &config, nil
}

// Save writes the current configuration to the configuration sqlite database
func (config *Config) Save() error {
	log.Println("Writing configuration to disk")
	_, err := ConfigDB.Exec("UPDATE config SET VolumeLevel = ?, LastChannel = ?, CmdPrefix = ?, MaxLines = ? WHERE Hostname = ?",
		config.Volume, config.Channel, config.Prefix, config.MaxLines, config.Hostname)
	if err != nil {
		return fmt.Errorf("saving config: %w", err)
	}
	return nil
}

// ChannelPath returns the names of the channels leading from (but excluding) the root to the last occupied channel, or
// false if there is none.
func (config *Config) ChannelPath() ([]string, bool) {
	if config.Channel == "" {
		return nil, false
	}
	var path []string
	if err := json.Unmarshal([]byte(config.Channel), &path); err != nil {
		return []string{config.Channel}, true // Older versions only saved the name of the channel
	}
	return path, true
}

// SetChannelPath sets the path returned by ChannelPath
func (config *Config) SetChannelPath(path []string) {
	if path == nil {
		path = []string{} // root, as opposed to null
	}
	output, err := json.Marshal(path)
	if err != nil {
		log.Println("[error] could not encode channel path:", err)
		return
	}
	config.Channel = string(output)
}
