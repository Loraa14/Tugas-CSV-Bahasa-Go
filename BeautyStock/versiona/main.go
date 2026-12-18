
package main

import (
	"bufio"
	"database/sql"
	"encoding/csv"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

type Produk struct {
	Kode            string
	Nama            string
	Kategori        string
	Harga           float64
	Stok            int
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

	if err := db.Ping(); err != nil {
		log.Fatal("Database tidak terhubung:", err)
	}

	fmt.Println("================================")
	fmt.Println("       BEAUTYSTOCK - VERSI A")
	fmt.Println("================================")
	fmt.Println("Koneksi database berhasil!")

	stats, err := imporCSVManual(db, "data/produk.csv")
	if err != nil {
		log.Fatal("Gagal impor CSV:", err)
	}

	fmt.Println("\n========== HASIL IMPOR ==========")
	fmt.Println("Total dibaca   :", stats.Dibaca)
	fmt.Println("Berhasil       :", stats.Berhasil)
	fmt.Println("Ditolak        :", stats.Ditolak)
	fmt.Println("Duplikat       :", stats.Duplikat)
	fmt.Printf("Waktu eksekusi : %v\n", time.Since(waktuMulai))

	var total int
	err = db.QueryRow("SELECT COUNT(*) FROM produk").Scan(&total)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println("Total produk database:", total)
}

// Membaca dan memvalidasi satu record CSV.
func bacaRecord(reader *csv.Reader) ([]string, error) {
	return reader.Read()
}

// Validasi data produk.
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

	harga, err := strconv.ParseFloat(
		strings.TrimSpace(record[3]), 64,
	)

	if err != nil || harga <= 0 {
		return p, fmt.Errorf("harga harus lebih dari 0")
	}

	stok, err := strconv.Atoi(
		strings.TrimSpace(record[4]),
	)

	if err != nil || stok < 0 {
		return p, fmt.Errorf("stok harus bilangan bulat minimal 0")
	}

	p.Harga = harga
	p.Stok = stok
	p.NilaiPersediaan = harga * float64(stok)

	return p, nil
}

// Import CSV manual dengan penyimpanan per baris.
func imporCSVManual(db *sql.DB, path string) (Statistik, error) {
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
		"logs/versiona.log",
		os.O_CREATE|os.O_APPEND|os.O_WRONLY,
		0644,
	)
	if err != nil {
		return stats, err
	}
	defer logFile.Close()

	logger := log.New(logFile, "", log.LstdFlags)

	reader := csv.NewReader(bufio.NewReader(file))
	reader.FieldsPerRecord = -1
	reader.TrimLeadingSpace = true

	// Membaca header.
	header, err := bacaRecord(reader)
	if err != nil {
		return stats, err
	}

	// Menghapus BOM jika terdapat pada awal file.
	if len(header) > 0 {
		header[0] = strings.TrimPrefix(header[0], "\uFEFF")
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

	// Menyimpan kode yang sudah digunakan.
	kodeTerpakai := make(map[string]bool)

	nomorBaris := 1

	for {
		record, err := bacaRecord(reader)

		if err == io.EOF {
			break
		}

		nomorBaris++
		stats.Dibaca++

		if err != nil {
			stats.Ditolak++
			logger.Printf(
				"Baris %d ditolak: %v",
				nomorBaris, err,
			)
			return stats, err
		}

		produk, err := validasiProduk(record)

		if err != nil {
			stats.Ditolak++
			logger.Printf(
				"Baris %d ditolak: %v",
				nomorBaris, err,
			)
			continue
		}

		// Cek duplikat dalam CSV.
		if kodeTerpakai[produk.Kode] {
			stats.Ditolak++
			stats.Duplikat++

			logger.Printf(
				"Baris %d duplikat: %s",
				nomorBaris, produk.Kode,
			)
			continue
		}

		kodeTerpakai[produk.Kode] = true

		// Cek duplikat dalam database.
		var jumlah int

		err = db.QueryRow(
			"SELECT COUNT(*) FROM produk WHERE kode_produk = ?",
			produk.Kode,
		).Scan(&jumlah)

		if err != nil {
			return stats, err
		}

		if jumlah > 0 {
			stats.Ditolak++
			stats.Duplikat++

			logger.Printf(
				"Baris %d duplikat database: %s",
				nomorBaris, produk.Kode,
			)
			continue
		}

		// Menyimpan data produk ke database.
		_, err = db.Exec(
			`INSERT INTO produk
			(kode_produk, nama, kategori, harga, stok, nilai_persediaan)
			VALUES (?, ?, ?, ?, ?, ?)`,
			produk.Kode,
			produk.Nama,
			produk.Kategori,
			produk.Harga,
			produk.Stok,
			produk.NilaiPersediaan,
		)

		if err != nil {
			stats.Ditolak++
			logger.Printf(
				"Baris %d gagal disimpan: %v",
				nomorBaris, err,
			)
			continue
		}

		stats.Berhasil++
	}

	fmt.Println("Import CSV manual selesai.")

	return stats, nil
}

// Mengambil konfigurasi database.
func getEnv(key, defaultValue string) string {
	value := os.Getenv(key)

	if value == "" {
		return defaultValue
	}

	return value
}
