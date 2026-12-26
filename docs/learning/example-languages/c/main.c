#include <stdio.h>
#include "tax.h"

static int rate(void) { return 5; }

int main(void) {
    printf("%d %d\n", rate(), tax(50));
    return 0;
}
