
package main

import (
	"database/sql"
	"encoding/csv"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	_ "github.com/go-sql-driver/mysql"
)

const batchSize = 500

type Produk struct {
	Kode            string
	Nama            string
	Kategori        string
	Harga           float64
	Stok             int
	NilaiPersediaan float64
}

type Statistik struct {
	Dibaca   int
	Berhasil int
	Ditolak  int
	Duplikat int
}

func main() {
	waktuMulai := time.Now()

	dbUser := getEnv("DB_USER", "root")
	dbPassword := getEnv("DB_PASSWORD", "")
	dbHost := getEnv("DB_HOST", "127.0.0.1")
	dbPort := getEnv("DB_PORT", "3306")
	dbName := getEnv("DB_NAME", "beauty_store")

	dsn := fmt.Sprintf(
		"%s:%s@tcp(%s:%s)/%s?parseTime=true&charset=utf8mb4",
		dbUser, dbPassword, dbHost, dbPort, dbName,
	)

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	db.SetConnMaxLifetime(5 * time.Minute)

	if err := db.Ping(); err != nil {
		log.Fatal("Database tidak terhubung:", err)
	}

	fmt.Println("================================")
	fmt.Println("       BEAUTYSTOCK - VERSI B")
	fmt.Println("================================")
	fmt.Println("Koneksi database berhasil!")

	stats, err := imporCSV(db, "data/produk.csv")
	if err != nil {
		log.Fatal("Gagal impor CSV:", err)
	}

	fmt.Println("\n========== HASIL IMPOR ==========")
	fmt.Println("Total dibaca   :", stats.Dibaca)
	fmt.Println("Berhasil       :", stats.Berhasil)
	fmt.Println("Ditolak        :", stats.Ditolak)
	fmt.Println("Duplikat       :", stats.Duplikat)
	fmt.Printf("Waktu eksekusi : %v\n", time.Since(waktuMulai))

	tampilkanProduk(db)
}

func imporCSV(db *sql.DB, path string) (Statistik, error) {
	var stats Statistik

	file, err := os.Open(path)
	if err != nil {
		return stats, err
	}
	defer file.Close()

	if err := os.MkdirAll("logs", 0755); err != nil {
		return stats, err
	}

	logFile, err := os.OpenFile(
		"logs/import.log",
		os.O_CREATE|os.O_APPEND|os.O_WRONLY,
		0644,
	)
	if err != nil {
		return stats, err
	}
	defer logFile.Close()

	logger := log.New(logFile, "", log.LstdFlags)

	reader := csv.NewReader(file)
	reader.TrimLeadingSpace = true

	header, err := reader.Read()
	if err != nil {
		return stats, err
	}

	headerExpected := []string{
		"kode_produk", "nama", "kategori", "harga", "stok",
	}

	if len(header) != len(headerExpected) {
		return stats, fmt.Errorf("jumlah kolom header tidak sesuai")
	}

	for i := range header {
		if strings.TrimSpace(strings.ToLower(header[i])) != headerExpected[i] {
			return stats, fmt.Errorf("header kolom %d tidak sesuai", i+1)
		}
	}

	// Menyimpan kode untuk mendeteksi duplikat CSV
	kodeTerpakai := make(map[string]bool)

	var batch []Produk
	nomorBaris := 1

	for {
		record, err := reader.Read()

		if err == io.EOF {
			break
		}

		nomorBaris++
		stats.Dibaca++

		if err != nil {
			stats.Ditolak++
			logger.Printf(
				"Baris %d ditolak: CSV tidak valid: %v",
				nomorBaris, err,
			)
			return stats, err
		}

		produk, err := validasiProduk(record)
		if err != nil {
			stats.Ditolak++
			logger.Printf("Baris %d ditolak: %v", nomorBaris, err)
			continue
		}

		if kodeTerpakai[produk.Kode] {
			stats.Ditolak++
			stats.Duplikat++
			logger.Printf(
				"Baris %d ditolak: kode produk duplikat %s",
				nomorBaris, produk.Kode,
			)
			continue
		}

		kodeTerpakai[produk.Kode] = true
		batch = append(batch, produk)

		if len(batch) >= batchSize {
			if err := simpanBatch(db, batch); err != nil {
				stats.Ditolak += len(batch)
				logger.Printf("Batch gagal disimpan: %v", err)
				batch = nil
				continue
			}

			stats.Berhasil += len(batch)
			batch = nil
		}
	}

	// Menyimpan sisa data yang belum mencapai 500 baris
	if len(batch) > 0 {
		if err := simpanBatch(db, batch); err != nil {
			stats.Ditolak += len(batch)
			logger.Printf("Batch terakhir gagal: %v", err)
		} else {
			stats.Berhasil += len(batch)
		}
	}

	fmt.Println("Import CSV selesai.")

	return stats, nil
}

func validasiProduk(record []string) (Produk, error) {
	var p Produk

	if len(record) != 5 {
		return p, fmt.Errorf("jumlah kolom harus 5")
	}

	p.Kode = strings.TrimSpace(record[0])
	p.Nama = strings.TrimSpace(record[1])
	p.Kategori = strings.TrimSpace(record[2])

	if p.Kode == "" {
		return p, fmt.Errorf("kode produk kosong")
	}

	if p.Nama == "" {
		return p, fmt.Errorf("nama produk kosong")
	}

	if p.Kategori == "" {
		return p, fmt.Errorf("kategori kosong")
	}

	harga, err := strconv.ParseFloat(strings.TrimSpace(record[3]), 64)
	if err != nil || harga <= 0 {
		return p, fmt.Errorf("harga harus berupa angka lebih dari 0")
	}

	stok, err := strconv.Atoi(strings.TrimSpace(record[4]))
	if err != nil || stok < 0 {
		return p, fmt.Errorf("stok harus bilangan bulat minimal 0")
	}

	p.Harga = harga
	p.Stok = stok
	p.NilaiPersediaan = harga * float64(stok)

	return p, nil
}

func simpanBatch(db *sql.DB, produkList []Produk) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}

	defer tx.Rollback()

	query := `
		INSERT INTO produk
		(kode_produk, nama, kategori, harga, stok, nilai_persediaan)
		VALUES (?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
		nama = VALUES(nama),
		kategori = VALUES(kategori),
		harga = VALUES(harga),
		stok = VALUES(stok),
		nilai_persediaan = VALUES(nilai_persediaan)
	`

	stmt, err := tx.Prepare(query)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, p := range produkList {
		_, err := stmt.Exec(
			p.Kode,
			p.Nama,
			p.Kategori,
			p.Harga,
			p.Stok,
			p.NilaiPersediaan,
		)

		if err != nil {
			return err
		}
	}

	return tx.Commit()
}

func tampilkanProduk(db *sql.DB) {
	rows, err := db.Query(`
		SELECT kode_produk, nama, kategori, harga, stok, nilai_persediaan
		FROM produk ORDER BY kode_produk
	`)
	if err != nil {
		log.Fatal(err)
	}
	defer rows.Close()

	var data [][]string

	for rows.Next() {
		var kode, nama, kategori string
		var harga, nilai float64
		var stok int

		err := rows.Scan(
			&kode, &nama, &kategori,
			&harga, &stok, &nilai,
		)
		if err != nil {
			log.Fatal(err)
		}

		data = append(data, []string{
			kode,
			nama,
			kategori,
			fmt.Sprintf("%.2f", harga),
			strconv.Itoa(stok),
			fmt.Sprintf("%.2f", nilai),
		})
	}

	if err := rows.Err(); err != nil {
		log.Fatal(err)
	}

	columns := []string{
		"kode_produk",
		"nama",
		"kategori",
		"harga",
		"stok",
		"nilai_persediaan",
	}

	fmt.Println("\n========== DATA PRODUK ==========")
	cetakTabel(columns, data)
	fmt.Println("Total produk:", len(data))
}

func cetakTabel(columns []string, data [][]string) {
	judul := make([]string, len(columns))
	lebar := make([]int, len(columns))
	rataKanan := make([]bool, len(columns))

	for i, kolom := range columns {
		judul[i] = strings.ToUpper(
			strings.ReplaceAll(kolom, "_", " "),
		)
		lebar[i] = utf8.RuneCountInString(judul[i])

		rataKanan[i] = kolom == "harga" ||
			kolom == "stok" ||
			kolom == "nilai_persediaan"
	}

	for _, baris := range data {
		for i, isi := range baris {
			if n := utf8.RuneCountInString(isi); n > lebar[i] {
				lebar[i] = n
			}
		}
	}

	garis := "+"
	for _, l := range lebar {
		garis += strings.Repeat("-", l+2) + "+"
	}

	fmt.Println(garis)
	cetakBaris(judul, lebar, rataKanan)
	fmt.Println(garis)

	for _, baris := range data {
		cetakBaris(baris, lebar, rataKanan)
	}

	fmt.Println(garis)
}

func cetakBaris(isi []string, lebar []int, rataKanan []bool) {
	fmt.Print("|")

	for i, teks := range isi {
		if rataKanan[i] {
			fmt.Printf(" %*s |", lebar[i], teks)
		} else {
			fmt.Printf(" %-*s |", lebar[i], teks)
		}
	}

	fmt.Println()
}

func getEnv(key, defaultValue string) string {
	value := os.Getenv(key)

	if value == "" {
		return defaultValue
	}

	return value
}
