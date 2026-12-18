"""Replay the same wire vectors that the Go implementation will consume."""

import json
import unittest
from pathlib import Path
from xml.etree import ElementTree

from enocean.protocol.constants import PARSE_RESULT
from enocean.protocol.packet import EventPacket, Packet, RadioPacket, ResponsePacket, UTETeachInPacket
from enocean.utils import from_hex_string


ROOT = Path(__file__).resolve().parents[1]


def vectors(name):
    path = ROOT / 'testdata' / (name + '.json')
    return json.loads(path.read_text(encoding='utf-8'))


def hex_bytes(data):
    return bytes(data).hex().upper()


def profile_id(value):
    return tuple(int(part, 16) for part in value.split('-'))


class CompatibilityTest(unittest.TestCase):
    def decode(self, frame):
        result, remaining, packet = Packet.parse_msg(bytearray.fromhex(frame))
        self.assertEqual(result, PARSE_RESULT.OK)
        self.assertFalse(remaining)
        self.assertEqual(hex_bytes(packet.build()), frame)
        return packet

    def test_packets(self):
        for case in vectors('packets'):
            with self.subTest(name=case['name']):
                p = self.decode(case['frame'])
                self.assertEqual(p.packet_type, case['type'])
                self.assertEqual(hex_bytes(p.data), case['data'])
                self.assertEqual(hex_bytes(p.optional), case['optional'])
                if 'radio' in case:
                    self.assertIsInstance(p, RadioPacket)
                    radio = dict(rorg=p.rorg, sender=p.sender_hex, destination=p.destination_hex,
                                 dbm=p.dBm, status=p.status, repeaters=p.repeater_count,
                                 learn=p.learn, contains_eep=p.contains_eep)
                    if p.contains_eep:
                        radio.update(func=p.rorg_func, type=p.rorg_type, manufacturer=p.rorg_manufacturer)
                    self.assertEqual(radio, case['radio'])
                if 'ute' in case:
                    self.assertIsInstance(p, UTETeachInPacket)
                    sender = case['ute']['sender']
                    reply = p.create_response_packet(from_hex_string(sender))
                    self.assertEqual(case['ute'], dict(
                        bidirectional=p.bidirectional, response_expected=p.response_expected,
                        request_type=p.request_type, channel=p.channel, eep_rorg=p.rorg_of_eep,
                        sender=sender, reply=hex_bytes(reply.build())))
                if 'response' in case:
                    self.assertIsInstance(p, ResponsePacket)
                    self.assertEqual(dict(code=p.response, data=hex_bytes(p.response_data)), case['response'])
                if 'event' in case:
                    self.assertIsInstance(p, EventPacket)
                    self.assertEqual(dict(code=p.event, data=hex_bytes(p.event_data)), case['event'])

    def test_streams(self):
        for case in vectors('streams'):
            with self.subTest(name=case['name']):
                result, remaining, packet = Packet.parse_msg(bytearray.fromhex(case['input']))
                self.assertEqual(result.name, case['result'])
                self.assertEqual(hex_bytes(remaining), case['remaining'])
                self.assertEqual(hex_bytes(packet.build()) if packet else None, case['frame'])

    def test_split_frames(self):
        for case in vectors('packets'):
            frame = bytearray.fromhex(case['frame'])
            for offset in range(1, len(frame)):
                with self.subTest(name=case['name'], offset=offset):
                    result, remaining, packet = Packet.parse_msg(frame[:offset])
                    self.assertEqual(result, PARSE_RESULT.INCOMPLETE)
                    self.assertIsNone(packet)
                    self.assertEqual(bytearray(remaining), frame[:offset])
                    self.decode(hex_bytes(remaining + list(frame[offset:])))

    def test_profile_readings(self):
        for case in vectors('profiles'):
            with self.subTest(eep=case['eep'], command=case.get('command'), direction=case.get('direction')):
                packet = self.decode(case['frame'])
                rorg, func, typ = profile_id(case['eep'])
                self.assertEqual(packet.rorg, rorg)
                packet.parse_eep(func, typ, direction=case.get('direction'), command=case.get('command'))
                actual = [dict(shortcut=key, raw=field['raw_value'], value=field['value'],
                               unit=field['unit'], description=field['description'])
                          for key, field in packet.parsed.items()]
                self.assertEqual(actual, case['fields'])
                for field, expected in zip(actual, case['fields']):
                    # Python compares True equal to 1, but the JSON types matter for consumers.
                    self.assertIs(type(field['value']), type(expected['value']))

    def test_transmit(self):
        for case in vectors('transmit'):
            with self.subTest(name=case['name']):
                if 'eep' in case:
                    packet = RadioPacket.create(
                        *profile_id(case['eep']), sender=from_hex_string(case['sender']),
                        destination=from_hex_string(case['destination']), learn=case['learn'],
                        direction=case.get('direction'), command=case.get('command'), **case['values'])
                else:
                    packet = Packet(case['type'], list(bytes.fromhex(case['data'])),
                                    list(bytes.fromhex(case['optional'])))
                self.assertEqual(hex_bytes(packet.build()), case['frame'])

    def test_catalog_coverage(self):
        # Parse strictly and case-sensitively, like Go's encoding/xml.
        root = ElementTree.parse(str(ROOT / 'enocean' / 'protocol' / 'EEP.xml'))
        layouts = {}
        for telegram in root.findall('telegram'):
            for group in telegram.findall('profiles'):
                for profile in group.findall('profile'):
                    eep = (int(telegram.attrib['rorg'], 16), int(group.attrib['func'], 16),
                           int(profile.attrib['type'], 16))
                    for data in profile.findall('data'):
                        key = (eep, int(data.get('direction', 0)), int(data.get('command', 0)))
                        self.assertNotIn(key, layouts)
                        layouts[key] = [field.attrib['shortcut'] for field in data]

        expected = {}
        for case in vectors('profiles'):
            key = (profile_id(case['eep']), case.get('direction', 0), case.get('command', 0))
            self.assertNotIn(key, expected)
            expected[key] = [field['shortcut'] for field in case['fields']]
        self.assertEqual(layouts, expected)
