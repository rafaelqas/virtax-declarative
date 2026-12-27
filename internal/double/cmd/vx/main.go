// Command vx stands in for the official client in scripts/simulate.py. It
// forwards its arguments to the double and answers only what that knows.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
)

func main() {
	body, _ := json.Marshal(os.Args[1:])
	r, err := http.Post("http://"+os.Getenv("DOUBLE_SIDE")+"/vx", "application/json", bytes.NewReader(body))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var a struct {
		Out  string
		Code int
	}
	json.NewDecoder(r.Body).Decode(&a)
	fmt.Print(a.Out)
	os.Exit(a.Code)
}
