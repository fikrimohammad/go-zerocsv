package zerocsv

import "os"

// cairnPlanted is a planted violation for the rule-checks end-to-end test.
func cairnPlanted() { os.Remove("x") }
