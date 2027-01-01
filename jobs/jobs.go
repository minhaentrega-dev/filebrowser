// Package jobs persiste operações em segundo plano (apagar, copiar,
// mover/renomear) para que continuem no servidor mesmo se a aba fechar,
// recarregar ou o serviço reiniciar.
package jobs

import "time"

const (
	ActionDelete = "delete"
	ActionCopy   = "copy"
	ActionMove   = "move"
	ActionRename = "rename"
)

const (
	StatusPending = "pending"
	StatusRunning = "running"
	StatusDone    = "done"
	StatusError   = "error"
)

// Item é uma operação dentro de um job. Dst já vem resolvido (ex.: sufixo
// de versão quando rename=true) e persistido, então retomar um copy não
// cria duplicatas versionadas: ele sobrescreve/completa o mesmo destino.
type Item struct {
	Src      string `json:"src"`
	Dst      string `json:"dst,omitempty"`
	Override bool   `json:"override,omitempty"`
	Rename   bool   `json:"rename,omitempty"`
	Status   string `json:"status"` // pending|done|error
	Started  bool   `json:"started,omitempty"`
	Error    string `json:"error,omitempty"`
	// Permanent só é definido internamente (exclusão definitiva de item da
	// lixeira); a API pública de jobs ignora/limpa estes campos.
	Permanent bool   `json:"permanent,omitempty"`
	TrashID   string `json:"trashID,omitempty"`
}

type Job struct {
	ID         string `json:"id" storm:"id"`
	UserID     uint   `json:"userID" storm:"index"`
	Action     string `json:"action"`
	Status     string `json:"status"` // pending|running|done|error
	Items      []Item `json:"items"`
	Total      int    `json:"total"`
	Done       int    `json:"done"`
	Failed     int    `json:"failed"`
	CreatedAt  int64  `json:"createdAt"`
	UpdatedAt  int64  `json:"updatedAt"`
	FinishedAt int64  `json:"finishedAt,omitempty"`
}

func (j *Job) Recount() {
	j.Done, j.Failed = 0, 0
	for _, it := range j.Items {
		switch it.Status {
		case StatusDone:
			j.Done++
		case StatusError:
			j.Failed++
		}
	}
	j.Total = len(j.Items)
	j.UpdatedAt = time.Now().Unix()
}

// Backend é implementado pelo BoltDB (storage/bolt).
type Backend interface {
	Save(j *Job) error
	Get(id string) (*Job, error)
	ListByUser(userID uint) ([]*Job, error)
	ListUnfinished() ([]*Job, error)
	Delete(id string) error
}

type Storage struct{ back Backend }

func NewStorage(back Backend) *Storage { return &Storage{back: back} }

func (s *Storage) Save(j *Job) error           { return s.back.Save(j) }
func (s *Storage) Get(id string) (*Job, error) { return s.back.Get(id) }
func (s *Storage) Delete(id string) error      { return s.back.Delete(id) }
func (s *Storage) ListByUser(id uint) ([]*Job, error) {
	return s.back.ListByUser(id)
}
func (s *Storage) ListUnfinished() ([]*Job, error) { return s.back.ListUnfinished() }
