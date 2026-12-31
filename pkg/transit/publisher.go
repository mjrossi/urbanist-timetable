package transit

// Publisher is implemented by providers whose data can name who publishes it.
// It makes no request, so the name is empty until the data has been loaded.
type Publisher interface {
	Publisher() string
}
