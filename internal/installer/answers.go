package installer

// answers is what the installer needs to know. The fields are text as the user typed it,
// trimmed; the validators in validate.go check them while they are typed.
type answers struct {
	// Dir is the folder for the compose files and .env, as an absolute path. Its last
	// element is also the name of the compose project.
	Dir string
	DB  database
	// DataDir is the folder of this machine for the books, covers and SQLite database,
	// as an absolute path. Empty means a Docker volume.
	DataDir string
	// ImportDir is a folder to import books from, as an absolute path, or empty.
	ImportDir string
	// ScanInterval is how often to scan ImportDir, such as "6h", or "0" for never.
	ScanInterval string
	Port         string
	// Proxy means that a reverse proxy with HTTPS runs on this machine.
	Proxy   bool
	S3      s3
	Account account
}

// The values of database.Driver, as in DB_DRIVER.
const (
	driverSQLite   = "sqlite"
	driverPostgres = "postgres"
	driverMySQL    = "mysql"
)

// database is where the server keeps its data. Without External, PostgreSQL and MySQL
// run in a container of their own, and the fields below it are not used.
type database struct {
	Driver   string
	External bool

	Host     string
	Port     string
	Name     string
	User     string
	Password string
}

// The values of s3.Kind. All but the first are object storage with the S3 API.
const (
	storageLocal     = ""           // with the other data
	storageRustFS    = "rustfs"     // RustFS, started next to the server
	storageOwnRustFS = "own-rustfs" // a RustFS server that is already there
	storageAmazon    = "amazon"
	storageOther     = "other" // another S3-compatible service
)

// s3 is where the books go. Without keys, the server looks for an IAM role.
type s3 struct {
	Kind   string
	Bucket string
	Region string
	// Endpoint is as the user typed it: see serverEndpoint for what the server gets.
	Endpoint  string
	Prefix    string
	PathStyle bool
	AccessKey string
	SecretKey string
	// Folder is the folder of this machine for the data of the RustFS that is started
	// next to the server. Empty means a Docker volume, or, in a continued
	// installation, what .env says.
	Folder string
}

// enabled reports whether the books go to object storage.
func (s s3) enabled() bool { return s.Kind != storageLocal }

// account is the first account, which becomes sudo.
type account struct {
	Username string
	Email    string
	Password string
}

// generated is what the installer adds to the answers to write the files.
type generated struct {
	Version    string // tag of the image
	SetupToken string
	DBPassword string // of the database in a container
	// User is the user of the containers, as "uid:gid", or empty for that of the image.
	User string
}
