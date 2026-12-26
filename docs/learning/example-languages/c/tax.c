#include "tax.h"

static int rate(void) { return 20; }

int tax(int amount) { return amount * rate() / 100; }
