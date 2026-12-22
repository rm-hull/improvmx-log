package improvmx

import "time"

type Address struct {
	Email string  `json:"email"`
	Name  *string `json:"name"`
}

type Event struct {
	ID        string    `json:"id"`
	Code      *int      `json:"code"`
	CreatedAt time.Time `json:"created_at"`
	Local     *string   `json:"local"`
	Message   *string   `json:"message"`
	Server    *string   `json:"server"`
	Status    *string   `json:"status"`
}

type Log struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Hostname  *string   `json:"hostname"`
	MessageID *string   `json:"message_id"`
	Subject   *string   `json:"subject"`
	Transport *string   `json:"transport"`
	Forward   *Address  `json:"forward"`
	Recipient *Address  `json:"recipient"`
	Sender    *Address  `json:"sender"`
	Events    []Event   `json:"events"`
}
