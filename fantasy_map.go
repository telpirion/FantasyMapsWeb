package main

// FantasyMap stores metadata for a submitted map document in Firestore.
type FantasyMap struct {
	DocumentID      string
	ComputedBBoxes  string // Bounding boxes computed from predicted bboxes
	Filename        string // Sanitized display filename as submitted by the user
	GcsURI          string // Cloud Storage location of the image
	PredictedBBoxes string
	Source          string
	UserID          string
}
