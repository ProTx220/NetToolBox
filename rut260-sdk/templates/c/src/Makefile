CC      ?= cc
CFLAGS  ?= -Os
CFLAGS  += -Wall -Wextra -std=gnu99
LDLIBS  += -lubus -lubox

BIN := @PKG@
OBJ := main.o

all: $(BIN)

$(BIN): $(OBJ)
	$(CC) $(LDFLAGS) -o $@ $^ $(LDLIBS)

%.o: %.c
	$(CC) $(CFLAGS) -c -o $@ $<

clean:
	rm -f $(BIN) $(OBJ)

.PHONY: all clean
