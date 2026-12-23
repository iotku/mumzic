package messages

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"image"
	"image/jpeg"
	_ "image/png"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/dhowden/tag"
	"github.com/iotku/mumzic/youtubedl"
	"github.com/nfnt/resize"
)

// Default Message size limits for Murmur
const (
	MaxMessageLengthWithImage    = 131072
	MaxMessageLengthWithoutImage = 5000
)

type MessageTable struct {
	table *strings.Builder
	cols  int
}

// pager remembers the results of someone's last list/search, for use with more/less
type pager struct {
	rows  []string
	start int // first row of the page they're looking at
}

var pagers = make(map[string]pager)
var pagersMu sync.Mutex

// SaveMoreRows adds the first rows limited by config.MaxLines to the provided
// table and then saves all rows for use with 'more' and 'less'. Rows may contain HTML.
func SaveMoreRows(sender string, maxLines int, rows []string, table MessageTable) int {
	numbered := make([]string, len(rows))
	for i, row := range rows {
		numbered[i] = strconv.Itoa(i) + ": " + row
	}

	pagersMu.Lock()
	pagers[sender] = pager{rows: numbered}
	pagersMu.Unlock()

	shown := page(numbered, 0, maxLines)
	for _, row := range shown {
		table.AddRow(row)
	}

	extra := len(rows) - len(shown)
	if extra != 0 {
		table.AddRow("---")
		table.AddRow("There are " + strconv.Itoa(extra) + " additional results.")
		table.AddRow("Use <b>more</b> and <b>less</b> to see them.")
	}

	return extra
}

// page returns up to maxLines rows beginning with start
func page(rows []string, start, maxLines int) []string {
	return rows[start:min(start+max(maxLines, 1), len(rows))]
}

// GetMore moves sender to the next page of their results and returns it
func GetMore(sender string, maxLines int) []string {
	pagersMu.Lock()
	defer pagersMu.Unlock()

	current := pagers[sender]
	next := current.start + max(maxLines, 1)
	if next >= len(current.rows) {
		return []string{"Nothing more"}
	}
	current.start = next
	pagers[sender] = current
	return page(current.rows, current.start, maxLines)
}

func GetMoreTable(sender string, maxLines int) string {
	table := MakeTable("More Results")
	for _, v := range GetMore(sender, maxLines) {
		table.AddRow(v)
	}
	return table.String()
}

// GetLess moves sender to the previous page of their results and returns it
func GetLess(sender string, maxLines int) []string {
	pagersMu.Lock()
	defer pagersMu.Unlock()

	current := pagers[sender]
	if current.start == 0 {
		return []string{"Nothing less"}
	}
	current.start = max(current.start-max(maxLines, 1), 0)
	pagers[sender] = current
	return page(current.rows, current.start, maxLines)
}

func GetLessTable(sender string, maxLines int) string {
	table := MakeTable("Less Results")
	for _, v := range GetLess(sender, maxLines) {
		table.AddRow(v)
	}
	return table.String()
}

// MakeTable generates a html table with the first parameter as a header on top of the table
// and subsequent as column headers for the table
func MakeTable(header string, columns ...string) MessageTable {
	var b strings.Builder
	fmt.Fprintf(&b, "<h2 style=\"margin-top:16px; margin-bottom:2px; margin-left:0px; margin-right:0px; -qt-block-indent:0; text-indent:0px;\"><b><u><span style=\"font-size:x-large\">%s</span></u></b></h2>", header)
	fmt.Fprintf(&b, "<table align=\"left\" border=\"0\" style=\"margin-top:0px; margin-bottom:0px; margin-left:0px; margin-right:0px;\" cellspacing=\"2\" cellpadding=\"0\"><thead>")
	if len(columns) != 0 {
		fmt.Fprintf(&b, "<tr>")
	}
	for _, v := range columns {
		fmt.Fprintf(&b, "<th align=\"left\">%s</th>", v)
	}
	if len(columns) != 0 {
		fmt.Fprintf(&b, "</tr>")
	}
	fmt.Fprintf(&b, "</thead><tbody>")
	return MessageTable{&b, len(columns)}
}

// AddRow adds cells to a MessageTable. Cells may contain HTML, so anything else needs to be escaped beforehand.
func (msgTbl MessageTable) AddRow(cells ...string) {
	fmt.Fprintf(msgTbl.table, "<tr>")
	for _, v := range cells {
		fmt.Fprintf(msgTbl.table, "<td><p>%s</p></td>", v)
	}
	fmt.Fprintf(msgTbl.table, "</tr>")
}

// String escapes the tbody and table elements of a MessageTable and then returns a string of the MessageTable
func (msgTbl MessageTable) String() string {
	fmt.Fprintf(msgTbl.table, "</tbody></table>")
	return msgTbl.table.String()
}

// FindCoverArtPath returns the path of an image next to playPath, preferring those named cover or folder
func FindCoverArtPath(playPath string) string {
	basedir := filepath.Dir(playPath)
	entries, err := os.ReadDir(basedir)
	if err != nil {
		return ""
	}

	var firstImage string
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		switch filepath.Ext(name) {
		case ".jpg", ".jpeg", ".png":
		default:
			continue
		}
		if entry.IsDir() {
			continue
		}

		path := filepath.Join(basedir, entry.Name())
		if strings.Contains(name, "cover") || strings.Contains(name, "folder") {
			return path
		}
		if firstImage == "" {
			firstImage = path
		}
	}
	return firstImage
}

// GenerateCoverArtImg creates a base64 encoded html <img>
// TODO: Find a way to get generated cover art to follow the larger limits (for messages that contain images)
//
//	for now, we make sure the image is less than maxSize to be well below the 5000 text limit the mumble server
//	imposes by default for text messages (that contain no image)
//
// TODO: Option to override limits for servers with modified settings
func GenerateCoverArtImg(image image.Image, maxBytes int) string {
	resizedImg := resize.Thumbnail(400, 100, image, resize.MitchellNetravali)
	const minQual = 30
	const maxQual = 80

	var buf bytes.Buffer
	var best string
	low, high := minQual, maxQual
	for low <= high { // We love binary search
		mid := (low + high) / 2 // midpoint
		buf.Reset()
		if err := jpeg.Encode(&buf, resizedImg, &jpeg.Options{Quality: mid}); err != nil {
			log.Println("Error encoding jpg in GenerateCoverArtImg: ", err)
			return ""
		}
		encodedStr := "<img src=\"data:img/jpeg;base64, " + base64.StdEncoding.EncodeToString(buf.Bytes()) + "\" />"

		if len(encodedStr) <= maxBytes {
			best = encodedStr
			low = mid + 1
		} else {
			high = mid - 1
		}
	}

	if len(best) > maxBytes {
		log.Println("[WARN] Generated album art was too big!")
		return "" // Don't return album art, it's certainly too big!
	}

	return best
}

func DecodeImage(filePath string) (image.Image, error) {
	if filePath == "" {
		return nil, errors.New("No path specified.")
	}

	// File path is currently controlled by song database which is considered a trusted source of information
	// This /should/ not change, but extra contingencies may be necessary if we start getting images from external sources
	// which could potentially have troublesome arbitrary filenames
	//#nosec G304
	file, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	img, _, err := image.Decode(file)
	return img, err
}

func NowPlaying(path, human string, isRadioMode bool, count int) string {
	header := "<h2><u>Now Playing</u></h2><table><tr><td>"
	var b strings.Builder
	b.WriteString(`</td><td><table><tr><td><a href="`)
	if youtubedl.IsURL(path) {
		b.WriteString(html.EscapeString(path))
	} else {
		b.WriteString(html.EscapeString("https://youtube.com/search?q=" + url.QueryEscape(human)))
	}
	b.WriteString(`">`)
	b.WriteString(html.EscapeString(human))
	b.WriteString(`</a></td></tr>`)

	if isRadioMode {
		b.WriteString(`<tr><td><b>Radio</b> Mode: <b>Enabled</b></td></tr>`)
	} else {
		fmt.Fprintf(&b, `<tr><td><b>%d</b> songs queued</td></tr>`, count)
	}
	b.WriteString(`</table></td></tr></table>`)

	// Generate Art Image in remaining space
	var artImg string
	var img image.Image
	var err error

	if youtubedl.IsURL(path) { // ytdlp thumbnail
		img, err = youtubedl.GetYtDLThumbnail(path)
	} else { // Local files
		img, err = GetEmbdedImage(path) // Get embeded image
		if err != nil {                 // Try looking for file
			img, err = DecodeImage(FindCoverArtPath(path))
		}
	}

	if img != nil {
		artImg = GenerateCoverArtImg(img, MaxMessageLengthWithoutImage-len(header)-b.Len())
	}

	if err != nil {
		log.Println("Could not generate thumbnail: " + err.Error())
	}

	return header + artImg + b.String()
}

// GetEmbdedImage decodes an embeded image from a media file as an image.Image
func GetEmbdedImage(filePath string) (image.Image, error) {
	//#nosec G304 - We trust that the mediadb is a secure source of file paths
	//              However, if we were to get filePath from a user controlled
	//              source this expectation may not hold.
	file, err := os.Open(filePath)
	if err != nil {
		return nil, errors.New("GetEmbdedImage: could not open path " + filePath)
	}
	defer file.Close()
	metadata, err := tag.ReadFrom(file)
	if err != nil {
		return nil, errors.New("GetEmbdedImage: could not read metadata")
	}

	pic := metadata.Picture()
	if pic == nil {
		return nil, errors.New("GetEmbdedImage: no image found in metadata")
	}

	// Convert bytes to an image.Image
	img, _, err := image.Decode(bytes.NewReader(pic.Data))
	if err != nil {
		return nil, err
	}
	return img, nil
}
