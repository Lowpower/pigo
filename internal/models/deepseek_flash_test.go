package models

import "testing"

func TestDeepSeekFlashKeepsMidConvoSystem(t *testing.T) {
	flash, ok := Lookup("deepseek", "deepseek-flash")
	if !ok || flash.Compat == nil || !flash.Compat.SupportsMidConvoSystemMessages {
		t.Fatalf("flash = %+v ok=%v", flash.Compat, ok)
	}
	pro, ok := Lookup("deepseek", "deepseek-v4-pro")
	if !ok {
		t.Fatal("missing deepseek-v4-pro")
	}
	if pro.Compat != nil && pro.Compat.SupportsMidConvoSystemMessages {
		t.Fatalf("pro = %+v", pro.Compat)
	}
}
