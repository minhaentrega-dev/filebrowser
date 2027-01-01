// Package trash persiste os metadados da lixeira (estilo Google Drive):
// apagar move o item para uma pasta oculta dentro do escopo do usuário e
// guarda aqui caminho original, tamanho e data de exclusão, para restaurar
// ou expurgar permanentemente após o prazo de retenção configurado.
package trash

// Item é um arquivo/pasta na lixeira. O conteúdo fica em
// /.minhanuvem-lixeira/<ID> dentro do escopo do usuário.
type Item struct {
	ID           string `json:"id" storm:"id"`
	UserID       uint   `json:"userID" storm:"index"`
	Name         string `json:"name"`
	OriginalPath string `json:"originalPath"`
	IsDir        bool   `json:"isDir"`
	Size         int64  `json:"size"`
	DeletedAt    int64  `json:"deletedAt"`
}

// Backend é implementado pelo BoltDB (storage/bolt).
type Backend interface {
	Save(it *Item) error
	Get(id string) (*Item, error)
	ListByUser(userID uint) ([]*Item, error)
	ListAll() ([]*Item, error)
	Delete(id string) error
}

type Storage struct{ back Backend }

func NewStorage(back Backend) *Storage { return &Storage{back: back} }

func (s *Storage) Save(it *Item) error          { return s.back.Save(it) }
func (s *Storage) Get(id string) (*Item, error) { return s.back.Get(id) }
func (s *Storage) Delete(id string) error       { return s.back.Delete(id) }
func (s *Storage) ListAll() ([]*Item, error)    { return s.back.ListAll() }
func (s *Storage) ListByUser(id uint) ([]*Item, error) {
	return s.back.ListByUser(id)
}
