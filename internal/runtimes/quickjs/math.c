// The two Math functions V8 does not take from ieee754.cc, as scriptc computes
// them in a compiled mod (scr_math_pow and scr_math_hypot_arr).

#include "ieee754.h"

// v8_pow answers the cases V8 answers itself and leaves the rest to the C
// library. pow(1, NaN) and pow(1, Infinity) are 1 in C and NaN in JavaScript.
// V8 squares for the exponent 2 and takes the root for 0.5, where pow can
// differ in the last bit.
double v8_pow(double base, double exponent) {
  if (isnan(exponent) || (isinf(exponent) && fabs(base) == 1.0)) {
    return NAN;
  }
  if (exponent == 2.0) {
    return base * base;
  }
  if (exponent == 0.5) {
    return isinf(base) ? INFINITY : sqrt(base + 0.0);
  }
  return pow(base, exponent);
}

// v8_hypot scales the numbers by the greatest, so no square overflows, and
// carries the rounding error of the sum. An infinity wins over a NaN.
double v8_hypot(const double* values, int count) {
  // Find the greatest.
  double scale = 0.0;
  int nan = 0;
  for (int i = 0; i < count; i++) {
    const double size = fabs(values[i]);
    if (isinf(size)) {
      return INFINITY;
    }
    if (isnan(size)) {
      nan = 1;
    }
    if (size > scale) {
      scale = size;
    }
  }
  if (nan) {
    return NAN;
  }
  if (scale == 0.0) {
    return 0.0;
  }

  // Sum the scaled squares.
  double sum = 0.0;
  double correction = 0.0;
  for (int i = 0; i < count; i++) {
    const double part = values[i] / scale;
    const double term = part * part - correction;
    const double next = sum + term;
    correction = (next - sum) - term;
    sum = next;
  }
  return scale * sqrt(sum);
}
