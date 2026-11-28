//go:build linux

package ble

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"
)

var (
	gattHandleCacheMu sync.Mutex
	gattHandleCache   = make(map[string]cachedGATTChar)
)

type cachedGATTChar struct {
	handle uint16
	props  byte
}

func (t *brcmTransport) WriteGATTBatch(mac string, addrType byte, charUUIDs []string, frames [][]byte) error {
	if t == nil || t.conn == nil {
		return fmt.Errorf("broadcom transport not open")
	}
	return t.conn.writeGATTBatch(mac, addrType, charUUIDs, frames)
}

func (t *mtkTransport) WriteGATTBatch(mac string, addrType byte, charUUIDs []string, frames [][]byte) error {
	if t == nil || t.conn == nil {
		return fmt.Errorf("mediatek transport not open")
	}
	return t.conn.writeGATTBatch(mac, addrType, charUUIDs, frames)
}

func parseMACLE(mac string) ([6]byte, error) {
	var out [6]byte
	hw, err := net.ParseMAC(strings.TrimSpace(mac))
	if err != nil || len(hw) != 6 {
		return out, fmt.Errorf("invalid BLE MAC %q", mac)
	}
	for i := 0; i < 6; i++ {
		out[i] = hw[5-i]
	}
	return out, nil
}

func formatATTUUID(b []byte) string {
	if len(b) == 2 {
		u16 := binary.LittleEndian.Uint16(b)
		return fmt.Sprintf("0000%04X-0000-1000-8000-00805F9B34FB", u16)
	}
	if len(b) == 16 {
		var r [16]byte
		for i := 0; i < 16; i++ {
			r[i] = b[15-i]
		}
		return fmt.Sprintf("%08X-%04X-%04X-%04X-%012X",
			binary.BigEndian.Uint32(r[0:4]),
			binary.BigEndian.Uint16(r[4:6]),
			binary.BigEndian.Uint16(r[6:8]),
			binary.BigEndian.Uint16(r[8:10]),
			r[10:16],
		)
	}
	return ""
}

// readHCIPacket reads either an HCI Event (0x04) or HCI ACL Data (0x02) packet.
func (c *h4Conn) readHCIPacket(timeout time.Duration) (byte, []byte, error) {
	deadline := time.Now().Add(timeout)
	var single [1]byte
	for {
		if err := c.readExact(single[:], deadline); err != nil {
			return 0, nil, err
		}
		if single[0] == 0x04 || single[0] == 0x02 {
			break
		}
	}
	frameDeadline := deadline
	if time.Until(frameDeadline) < 300*time.Millisecond {
		frameDeadline = time.Now().Add(300 * time.Millisecond)
	}
	if single[0] == 0x04 {
		var hdr [2]byte
		if err := c.readExact(hdr[:], frameDeadline); err != nil {
			return 0, nil, fmt.Errorf("read hci evt hdr: %w", err)
		}
		plen := int(hdr[1])
		out := make([]byte, 1+plen)
		out[0] = hdr[0]
		if plen > 0 {
			if err := c.readExact(out[1:], frameDeadline); err != nil {
				return 0, nil, fmt.Errorf("read hci evt payload: %w", err)
			}
		}
		return 0x04, out, nil
	}
	var hdr [4]byte
	if err := c.readExact(hdr[:], frameDeadline); err != nil {
		return 0, nil, fmt.Errorf("read hci acl hdr: %w", err)
	}
	dlen := int(binary.LittleEndian.Uint16(hdr[2:4]))
	out := make([]byte, 4+dlen)
	copy(out[:4], hdr[:])
	if dlen > 0 {
		if err := c.readExact(out[4:], frameDeadline); err != nil {
			return 0, nil, fmt.Errorf("read hci acl payload: %w", err)
		}
	}
	return 0x02, out, nil
}

func (c *h4Conn) sendACL(connHandle, l2capCID uint16, pdu []byte) error {
	pkt := make([]byte, 9+len(pdu))
	pkt[0] = 0x02
	binary.LittleEndian.PutUint16(pkt[1:3], (connHandle&0x0FFF)|0x2000) // PB=10 (first), BC=00
	binary.LittleEndian.PutUint16(pkt[3:5], uint16(4+len(pdu)))
	binary.LittleEndian.PutUint16(pkt[5:7], uint16(len(pdu)))
	binary.LittleEndian.PutUint16(pkt[7:9], l2capCID)
	copy(pkt[9:], pdu)
	return c.writeAll(pkt)
}

func (c *h4Conn) waitATTPDU(connHandle uint16, timeout time.Duration) ([]byte, error) {
	deadline := time.Now().Add(timeout)
	var reasm []byte
	var expectedLen int
	for {
		rem := time.Until(deadline)
		if rem <= 0 {
			return nil, fmt.Errorf("att response timeout")
		}
		ptype, data, err := c.readHCIPacket(rem)
		if err != nil {
			return nil, err
		}
		if ptype == 0x04 {
			if len(data) >= 4 && data[0] == 0x05 { // Disconnection Complete
				dh := binary.LittleEndian.Uint16(data[2:4]) & 0x0FFF
				if dh == connHandle {
					return nil, fmt.Errorf("ble disconnected (reason=0x%02X)", data[4])
				}
			}
			continue
		}
		if len(data) < 4 {
			continue
		}
		hf := binary.LittleEndian.Uint16(data[0:2])
		if hf&0x0FFF != connHandle {
			continue
		}
		pb := (hf >> 12) & 0x03
		payload := data[4:]
		if pb == 0x02 { // First L2CAP fragment
			if len(payload) < 4 {
				continue
			}
			l2len := int(binary.LittleEndian.Uint16(payload[0:2]))
			cid := binary.LittleEndian.Uint16(payload[2:4])
			if cid != 0x0004 {
				continue
			}
			frag := payload[4:]
			if len(frag) >= l2len {
				return frag[:l2len], nil
			}
			reasm = append([]byte(nil), frag...)
			expectedLen = l2len
		} else if pb == 0x01 && expectedLen > 0 {
			reasm = append(reasm, payload...)
			if len(reasm) >= expectedLen {
				return reasm[:expectedLen], nil
			}
		}
	}
}

func (c *h4Conn) waitLEConnect(timeout time.Duration) (uint16, error) {
	deadline := time.Now().Add(timeout)
	for {
		rem := time.Until(deadline)
		if rem <= 0 {
			return 0, fmt.Errorf("ble connect timeout")
		}
		ptype, data, err := c.readHCIPacket(rem)
		if err != nil {
			return 0, err
		}
		if ptype != 0x04 || len(data) < 2 {
			continue
		}
		if data[0] != 0x3E {
			continue
		}
		sub := data[1]
		if (sub == 0x01 || sub == 0x0A) && len(data) >= 5 {
			status := data[2]
			if status != 0x00 {
				return 0, fmt.Errorf("ble connection failed (status=0x%02X)", status)
			}
			handle := binary.LittleEndian.Uint16(data[3:5]) & 0x0FFF
			return handle, nil
		}
	}
}

func (c *h4Conn) disconnectHandle(connHandle uint16) {
	var params [3]byte
	binary.LittleEndian.PutUint16(params[0:2], connHandle&0x0FFF)
	params[2] = 0x13 // Remote User Terminated Connection
	_, _, _ = c.sendCmd(0x0406, params[:], 500*time.Millisecond)
	deadline := time.Now().Add(800 * time.Millisecond)
	for time.Now().Before(deadline) {
		ptype, data, err := c.readHCIPacket(time.Until(deadline))
		if err != nil {
			break
		}
		if ptype == 0x04 && len(data) >= 4 && data[0] == 0x05 {
			if binary.LittleEndian.Uint16(data[2:4])&0x0FFF == connHandle {
				break
			}
		}
	}
}

func (c *h4Conn) exchangeATTMTU(connHandle uint16, mtu uint16) {
	pdu := []byte{0x02, byte(mtu), byte(mtu >> 8)}
	if err := c.sendACL(connHandle, 0x0004, pdu); err != nil {
		return
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := c.waitATTPDU(connHandle, time.Until(deadline))
		if err != nil || len(resp) == 0 {
			return
		}
		if resp[0] == 0x03 || resp[0] == 0x01 {
			return
		}
	}
}

// waitATTResponse waits for a specific ATT response opcode (or 0x01 ATT Error Response),
// ignoring asynchronous notifications (0x1B) or late MTU responses (0x03).
func (c *h4Conn) waitATTResponse(connHandle uint16, wantOpcode byte, timeout time.Duration) ([]byte, error) {
	deadline := time.Now().Add(timeout)
	for {
		rem := time.Until(deadline)
		if rem <= 0 {
			return nil, fmt.Errorf("att response 0x%02X timeout", wantOpcode)
		}
		resp, err := c.waitATTPDU(connHandle, rem)
		if err != nil {
			return nil, err
		}
		if len(resp) == 0 {
			continue
		}
		if resp[0] == wantOpcode || resp[0] == 0x01 {
			return resp, nil
		}
		if resp[0] == 0x02 {
			// Peer sent Exchange MTU Request; reply with 247-byte MTU.
			_ = c.sendACL(connHandle, 0x0004, []byte{0x03, 0xF7, 0x00})
		}
	}
}

func (c *h4Conn) discoverWriteChar(connHandle uint16, targetUUIDs []string) (uint16, byte, error) {
	want := make(map[string]struct{}, len(targetUUIDs))
	for _, u := range targetUUIDs {
		want[strings.ToUpper(strings.TrimSpace(u))] = struct{}{}
	}
	startHandle := uint16(0x0001)
	for startHandle <= 0xFFFF {
		req := make([]byte, 7)
		req[0] = 0x08 // ATT Read By Type Request
		binary.LittleEndian.PutUint16(req[1:3], startHandle)
		binary.LittleEndian.PutUint16(req[3:5], 0xFFFF)
		binary.LittleEndian.PutUint16(req[5:7], 0x2803) // GATT Characteristic Declaration
		if err := c.sendACL(connHandle, 0x0004, req); err != nil {
			return 0, 0, err
		}
		resp, err := c.waitATTResponse(connHandle, 0x09, 2500*time.Millisecond)
		if err != nil {
			return 0, 0, err
		}
		if len(resp) >= 5 && resp[0] == 0x01 {
			if resp[4] == 0x0A { // Attribute Not Found
				break
			}
			return 0, 0, fmt.Errorf("att discover error 0x%02X", resp[4])
		}
		if len(resp) < 2 || resp[0] != 0x09 {
			return 0, 0, fmt.Errorf("unexpected att opcode 0x%02X", resp[0])
		}
		pairLen := int(resp[1])
		if pairLen < 7 {
			break
		}
		var lastDecl uint16
		for off := 2; off+pairLen <= len(resp); off += pairLen {
			pair := resp[off : off+pairLen]
			declHandle := binary.LittleEndian.Uint16(pair[0:2])
			props := pair[2]
			valHandle := binary.LittleEndian.Uint16(pair[3:5])
			uuid := formatATTUUID(pair[5:])
			lastDecl = declHandle
			if _, ok := want[uuid]; ok {
				return valHandle, props, nil
			}
		}
		if lastDecl == 0 || lastDecl == 0xFFFF {
			break
		}
		startHandle = lastDecl + 1
	}
	return 0, 0, fmt.Errorf("target GATT characteristic not found (%v)", targetUUIDs)
}

func (c *h4Conn) writeGATTBatch(mac string, addrType byte, charUUIDs []string, frames [][]byte) error {
	if len(frames) == 0 {
		return nil
	}
	macLE, err := parseMACLE(mac)
	if err != nil {
		return err
	}

	// Ensure passive scan is cleanly disabled and no prior LE_Create_Connection is pending.
	for attempt := 0; attempt < 2; attempt++ {
		st, _, serr := c.sendCmd(0x200C, []byte{0x00, 0x00}, 1500*time.Millisecond)
		if serr == nil && (st == 0x00 || st == 0x0C) {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	_, _, _ = c.sendCmd(0x200E, nil, 500*time.Millisecond) // cancel any leftover pending connect
	c.drain(50 * time.Millisecond)
	defer func() {
		c.drain(20 * time.Millisecond)
		_ = c.enablePassiveScan()
	}()

	// HCI_LE_Create_Connection (0x200D)
	var cp [25]byte
	binary.LittleEndian.PutUint16(cp[0:2], 0x0060) // scan interval 60ms
	binary.LittleEndian.PutUint16(cp[2:4], 0x0030) // scan window 30ms
	cp[4] = 0x00                                   // initiator filter policy: peer addr
	cp[5] = addrType                               // 0x00 public, 0x01 random
	copy(cp[6:12], macLE[:])
	cp[12] = 0x00                                    // own address type: public
	binary.LittleEndian.PutUint16(cp[13:15], 0x0018) // conn interval min 30ms
	binary.LittleEndian.PutUint16(cp[15:17], 0x0028) // conn interval max 50ms
	binary.LittleEndian.PutUint16(cp[17:19], 0x0000) // latency
	binary.LittleEndian.PutUint16(cp[19:21], 0x0190) // supervision timeout 4s
	binary.LittleEndian.PutUint16(cp[21:23], 0x0000)
	binary.LittleEndian.PutUint16(cp[23:25], 0x0000)

	if st, _, cerr := c.sendCmd(0x200D, cp[:], 1500*time.Millisecond); cerr != nil || st != 0x00 {
		return fmt.Errorf("LE_Create_Connection failed (status=0x%02X err=%v)", st, cerr)
	}
	connHandle, err := c.waitLEConnect(6 * time.Second)
	if err != nil {
		_, _, _ = c.sendCmd(0x200E, nil, 600*time.Millisecond) // LE_Create_Connection_Cancel
		return err
	}
	defer c.disconnectHandle(connHandle)

	c.exchangeATTMTU(connHandle, 247)

	cacheKey := strings.ToUpper(strings.TrimSpace(mac))
	gattHandleCacheMu.Lock()
	cached, hasCached := gattHandleCache[cacheKey]
	gattHandleCacheMu.Unlock()

	if !hasCached {
		vh, props, derr := c.discoverWriteChar(connHandle, charUUIDs)
		if derr != nil {
			return derr
		}
		cached = cachedGATTChar{handle: vh, props: props}
		gattHandleCacheMu.Lock()
		gattHandleCache[cacheKey] = cached
		gattHandleCacheMu.Unlock()
	}

	useWriteWithResp := (cached.props&0x08) != 0 || (cached.props&0x04) == 0
	for i, frame := range frames {
		pdu := make([]byte, 3+len(frame))
		if useWriteWithResp {
			pdu[0] = 0x12 // ATT Write Request
		} else {
			pdu[0] = 0x52 // ATT Write Command
		}
		binary.LittleEndian.PutUint16(pdu[1:3], cached.handle)
		copy(pdu[3:], frame)
		if err := c.sendACL(connHandle, 0x0004, pdu); err != nil {
			return fmt.Errorf("gatt write frame %d: %w", i, err)
		}
		if useWriteWithResp {
			resp, werr := c.waitATTResponse(connHandle, 0x13, 2500*time.Millisecond)
			if werr != nil {
				if errors.Is(werr, errReadTimeout) {
					return fmt.Errorf("gatt write ack timeout on frame %d", i)
				}
				return fmt.Errorf("gatt write frame %d: %w", i, werr)
			}
			if len(resp) > 0 && resp[0] == 0x01 && len(resp) >= 5 {
				// Invalid cached handle? Clear cache so next attempt rediscovers.
				gattHandleCacheMu.Lock()
				delete(gattHandleCache, cacheKey)
				gattHandleCacheMu.Unlock()
				return fmt.Errorf("gatt write error 0x%02X on frame %d", resp[4], i)
			}
		}
		if i+1 < len(frames) {
			time.Sleep(35 * time.Millisecond)
		}
	}
	return nil
}
