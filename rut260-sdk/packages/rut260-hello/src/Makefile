# Plain makefile: the OpenWrt package Makefile passes CC/CFLAGS/LDFLAGS.
# Also usable by hand after: eval "$(../../rsdk env)"
CC      ?= cc
CFLAGS  ?= -Os
CFLAGS  += -Wall -Wextra -std=gnu99
LDLIBS  += -lubus -lubox

BIN := rut260-hello
OBJ := main.o

all: $(BIN)

$(BIN): $(OBJ)
	$(CC) $(LDFLAGS) -o $@ $^ $(LDLIBS)

%.o: %.c
	$(CC) $(CFLAGS) -c -o $@ $<

clean:
	rm -f $(BIN) $(OBJ)

.PHONY: all clean
