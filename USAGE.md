## Command List
Currently, the bot defaults to "!" for the command prefix, therefore to use **play** you would type **!play** into the messagebox.

Note: PMing the bot currently doesn't have the prefix for commands, so **!summon** would just be **summon**

### Control
| Command | Info                      | Notes                                         |
|---------|---------------------------|-----------------------------------------------|
| !summon | Bot joins sender's channel| PM the bot if you are not in the same channel | 
| !help   | Link to this page         |                                               |
| !saveconf | Save volume and channel | Also happens when the bot shuts down          |
| !reload | Reload `whitelist.txt`    | See [README](README.md#allowed-urls)          |
| !uinfo  | Certificate hash of the bot |                                             |

### Playback
| Command                      | Info                                               | Notes                                                                 |
|------------------------------|----------------------------------------------------|-----------------------------------------------------------------------|
| play/add [ID, URL or search] | Play track via ID, URL or YouTube search           | Numeric IDs (found with !search) or Youtube/Soundcloud URL            |
| random/rand [#]              | Add Random Tracks                                  | Random track(s) from filesystem, 5 at most by default                 |
| radio                        | Starts/Stops "Radio Mode"                          | Shuffles through local media files whenever the playlist runs out     |
| stop                         | Stop playing track                                 | Ends "Radio Mode". !play without arguments restarts the track         |
| skip/next [#]                | skip # amount of tracks                            | Default 1. Only skips 1 if there are less than # tracks left          |
| playnow  [ID, URL or search] | Play provided ID or URL immediately                |                                                                       |
| playnext/addnext [ID, URL or search] | Add the provided ID or URL after the current track |                                                                       |


### Playlist
| Command                               | Info                                     | Notes |
|---------------------------------------|------------------------------------------|-------|
| list                                  | Show current track list                  |       |
| search/find [Arist Name / Track Name] | Find tracks from local files             |       |
| more                                  | Show additional results from list/search |       |
| less                                  | Show previous results from list/search   |       |

### Audio
| Command          | Info                                  | Notes                                                                     |
|------------------|---------------------------------------|---------------------------------------------------------------------------|
| volume [1-100]   | Set Volume percentage                 |                                                                           |
| target           | Send audio to you directly            | Works no matter what channel you are in as long as Whispers are enabled   |
| untarget         | Don't send audio to you directly      | Remove you from audio targetting list                                     |
| retarget         | Send the list of targets again        | Only needed if targets stopped receiving audio                            |

## Generating a local media.db (for local file playback)

Currently, "genMusicSQLiteDB" ([found here](https://github.com/iotku/genMusicSQLiteDB)) is used to create a local database of local files for the bot to play.
Without a media.db present only ytdl links will work.

### Create media.db for mumzic
`$ gendb [path/to/music/directory]`
