package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"time"

	"teon.network/exchangeapi"
	"teon.network/exchangeclient"
	"teon.network/transaction"
)

func main() {
	nodeURL := flag.String("node", "http://127.0.0.1:8080", "TEON node root URL")
	depositAddress := flag.String("address", "", "exchange deposit address")
	cursor := flag.String("cursor", "", "previously committed event cursor")
	flag.Parse()

	if !transaction.IsAddress(*depositAddress) {
		log.Fatal("-address must be a canonical TEON address")
	}
	client, err := exchangeclient.New(*nodeURL, &http.Client{Timeout: 10 * time.Second})
	if err != nil {
		log.Fatal(err)
	}

	page, err := client.Events(context.Background(), *cursor, 500)
	if err != nil {
		log.Fatal(err)
	}
	for _, event := range page.Events {
		if event.Kind != "native_transfer" ||
			event.Asset.ID != exchangeapi.NativeAssetID ||
			event.Transaction.To != *depositAddress ||
			!event.Final {
			continue
		}
		fmt.Printf(
			"deposit tx=%s amount_units=%s block=%d\n",
			event.ID,
			event.Transaction.AmountUnits,
			event.BlockHeight,
		)
	}
	fmt.Printf("commit_cursor=%s has_more=%t\n", page.NextCursor, page.HasMore)
}
