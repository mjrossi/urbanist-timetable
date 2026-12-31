package transit

// Credit says whose data a display shows.
type Credit struct {
	Text string
	// URL is where the data's terms are, or empty, and Label the text of a
	// link to it.
	URL, Label string
}

// Publisher is implemented by providers whose data can name who publishes it.
// It makes no request, so the name is empty until the data has been loaded.
type Publisher interface {
	Publisher() string
}
