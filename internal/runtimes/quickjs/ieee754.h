// V8's Math functions, for the interpreter. The C library rounds the last bit
// of some of them the other way, so a script and its compiled build would
// answer Math.sin and others differently.
//
// engine.c points QuickJS at the functions of one and two numbers, and
// runtime.c replaces Math.hypot.

#pragma once

#include <math.h>

double v8_acos(double x);
double v8_acosh(double x);
double v8_asin(double x);
double v8_asinh(double x);
double v8_atan(double x);
double v8_atanh(double x);
double v8_cbrt(double x);
double v8_cos(double x);
double v8_cosh(double x);
double v8_exp(double x);
double v8_expm1(double x);
double v8_log(double x);
double v8_log10(double x);
double v8_log1p(double x);
double v8_log2(double x);
double v8_sin(double x);
double v8_sinh(double x);
double v8_tan(double x);
double v8_tanh(double x);
double v8_atan2(double y, double x);

// v8_pow is Math.pow and the ** operator.
double v8_pow(double base, double exponent);

// v8_hypot is Math.hypot of the count numbers at values.
double v8_hypot(const double* values, int count);
