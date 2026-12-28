// The QuickJS engine with V8's Math. The names below stand for the C library's
// functions, so Math's methods and the ** operator all reach ieee754.h's.

#include "ieee754.h"

#define acos v8_acos
#define acosh v8_acosh
#define asin v8_asin
#define asinh v8_asinh
#define atan v8_atan
#define atan2 v8_atan2
#define atanh v8_atanh
#define cbrt v8_cbrt
#define cos v8_cos
#define cosh v8_cosh
#define exp v8_exp
#define expm1 v8_expm1
#define log v8_log
#define log10 v8_log10
#define log1p v8_log1p
#define log2 v8_log2
#define pow v8_pow
#define sin v8_sin
#define sinh v8_sinh
#define tan v8_tan
#define tanh v8_tanh

#include "quickjs.c"
