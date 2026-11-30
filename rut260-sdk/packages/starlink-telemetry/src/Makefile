CC      ?= cc
CFLAGS  ?= -Os
CFLAGS  += -Wall -Wextra -std=gnu99
LDLIBS  += -lcurl

BIN := starlinkctl
OBJ := starlinkctl.o dish.o grpc.o pb.o out.o monitor.o

all: $(BIN)

$(BIN): $(OBJ)
	$(CC) $(LDFLAGS) -o $@ $^ $(LDLIBS)

%.o: %.c pb.h dish.h grpc.h out.h monitor.h
	$(CC) $(CFLAGS) -c -o $@ $<

clean:
	rm -f $(BIN) $(OBJ)

.PHONY: all clean
