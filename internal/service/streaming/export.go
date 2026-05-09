package streaming

import "net/http"

type SSEEvent = streamSSEEvent

func WriteSSEEvents(w http.ResponseWriter, events []SSEEvent) {
	writeSSEEvents(w, events)
}

func HandleMessagesStream(w http.ResponseWriter, r *http.Request, provider *Provider, req MessagesRequest) {
	handleMessagesStream(w, r, provider, req)
}

func HandleMessagesStreamBuffered(w http.ResponseWriter, r *http.Request, provider *Provider, req MessagesRequest) {
	handleMessagesStreamBuffered(w, r, provider, req)
}
