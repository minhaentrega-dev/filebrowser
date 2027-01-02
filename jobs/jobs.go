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
	ActionImport = "import"
)

const (
	StatusPending   = "pending"
	StatusRunning   = "running"
	StatusDone      = "done"
	StatusError     = "error"
	StatusCancelled = "cancelled"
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
	// Deleted: importação em modo mover apagou este item da origem
	// depois de copiar e verificar no destino.
	Deleted bool `json:"deleted,omitempty"`
}

type Job struct {
	ID         string `json:"id" storm:"id"`
	UserID     uint   `json:"userID" storm:"index"`
	Action     string `json:"action"`
	Status     string `json:"status"` // pending|running|done|error|cancelled
	Items      []Item `json:"items"`
	Total      int    `json:"total"`
	Done       int    `json:"done"`
	Failed     int    `json:"failed"`
	CreatedAt  int64  `json:"createdAt"`
	UpdatedAt  int64  `json:"updatedAt"`
	FinishedAt int64  `json:"finishedAt,omitempty"`

	// Importação (ActionImport): origem é um provedor conectado, destino
	// é uma pasta do cofre. Progresso real vem do rclone copy.
	ProviderID   string `json:"providerId,omitempty"`
	SourceName   string `json:"sourceName,omitempty"`
	Dest         string `json:"dest,omitempty"`
	Overwrite    bool   `json:"overwrite,omitempty"`
	Move         bool   `json:"move,omitempty"`
	FilesDeleted int64  `json:"filesDeleted,omitempty"`
	BwLimit      string `json:"bwlimit,omitempty"`
	BytesTotal   int64  `json:"bytesTotal,omitempty"`
	BytesDone    int64  `json:"bytesDone,omitempty"`
	FilesTotal   int64  `json:"filesTotal,omitempty"`
	FilesDone    int64  `json:"filesDone,omitempty"`
	FilesSkipped int64  `json:"filesSkipped,omitempty"`
	SpeedBps     int64  `json:"speedBps,omitempty"`
	EtaSeconds   int64  `json:"etaSeconds,omitempty"`
	Note         string `json:"note,omitempty"`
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
