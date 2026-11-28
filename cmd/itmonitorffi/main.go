package main

/*
#include <stdlib.h>
*/
import "C"
import (
	"encoding/json"
	"itmo-sport/internal/itmonitor"
	"unsafe"
)

//export ItmonitorABIVersion
func ItmonitorABIVersion() C.int { return 1 }

//export ItmonitorCall
func ItmonitorCall(input *C.char, length C.int) *C.char {
	var reply struct {
		Data  json.RawMessage `json:"data,omitempty"`
		Error string          `json:"error,omitempty"`
	}
	var req itmonitor.MobileRequest
	if input == nil || length <= 0 || length > 131072 || json.Unmarshal(C.GoBytes(unsafe.Pointer(input), length), &req) != nil {
		reply.Error = "Некорректный запрос к Go"
	} else {
		v, e := itmonitor.MobileCall(req)
		if e != nil {
			reply.Error = e.Error()
		} else {
			reply.Data = v
		}
	}
	raw, _ := json.Marshal(reply)
	return C.CString(string(raw))
}

//export ItmonitorFree
func ItmonitorFree(ptr unsafe.Pointer) { C.free(ptr) }
func main()                        {}
