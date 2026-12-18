"""Builds the Anki test decks in this folder with the official anki package.

    python3 -m venv /tmp/ankienv && /tmp/ankienv/bin/pip install anki
    /tmp/ankienv/bin/python service/db/testdata/make_anki_fixtures.py

Writes anki-modern.apkg (collection.anki21b, the default since Anki 23.10)
and anki-legacy.apkg ("Support older Anki versions": collection.anki21).
"""
import os
import tempfile

from anki.collection import Collection, DeckIdLimit
from anki.import_export_pb2 import ExportAnkiPackageOptions

HERE = os.path.dirname(os.path.abspath(__file__))


def build(path):
    col = Collection(path)
    mm = col.models

    basic = mm.new("Chinese (basic)")
    for name in ["Hanzi", "Pinyin", "Meaning", "Example"]:
        mm.add_field(basic, mm.new_field(name))
    for name, q, a in [("Recognition", "{{Hanzi}}", "{{Meaning}}"),
                       ("Recall", "{{Meaning}}", "{{Hanzi}}")]:
        t = mm.new_template(name)
        t["qfmt"], t["afmt"] = q, a
        mm.add_template(basic, t)
    mm.add(basic)
    basic = mm.by_name("Chinese (basic)")

    plain = mm.new("Vokabeln")
    for name in ["Front", "Back", "Extra"]:
        mm.add_field(plain, mm.new_field(name))
    t = mm.new_template("Card 1")
    t["qfmt"], t["afmt"] = "{{Front}}", "{{Back}}"
    mm.add_template(plain, t)
    mm.add(plain)
    plain = mm.by_name("Vokabeln")

    pairs = mm.new("Pairs")
    for name in ["Word", "Alt", "Meaning"]:
        mm.add_field(pairs, mm.new_field(name))
    t = mm.new_template("Card 1")
    t["qfmt"], t["afmt"] = "{{Word}}", "{{Meaning}}"
    mm.add_template(pairs, t)
    mm.add(pairs)
    pairs = mm.by_name("Pairs")

    hsk1 = col.decks.id("Chinese::HSK1")
    lesson2 = col.decks.id("Chinese::HSK1::Lesson 2")

    def add(model, deck, fields, tags=()):
        n = col.new_note(model)
        for k, v in fields.items():
            n[k] = v
        n.tags = list(tags)
        col.add_note(n, deck)
        return n

    add(basic, hsk1, {"Hanzi": "你好", "Pinyin": "nǐ hǎo",
                      "Meaning": "hello; hi", "Example": "你好，老师！"},
        ["lesson1"])
    add(basic, hsk1, {"Hanzi": "<b>谢谢</b>", "Pinyin": "xiè&nbsp;xie",
                      "Meaning": "thank you<br>thanks"},
        ["lesson1", "leech", "marked"])
    add(basic, lesson2, {"Hanzi": "說話", "Pinyin": "shuo1 hua4",
                         "Meaning": "to speak"}, ["Lesson::Two"])
    bye = add(basic, hsk1, {"Hanzi": "再见", "Pinyin": "zài jiàn",
                            "Meaning": "goodbye [sound:zaijian.mp3]"})
    col.sched.suspend_cards(bye.card_ids())
    add(plain, lesson2, {"Front": "吃", "Back": "essen; die Mahlzeit",
                         "Extra": "chī"})
    add(plain, lesson2, {"Front": "喝", "Back": "trinken", "Extra": "hē"})
    add(mm.by_name("Cloze"), hsk1, {"Text": "{{c1::学习::to study}}",
                                    "Back Extra": "xuéxí"})
    for word, alt, meaning in [("说话", "說話", "to talk"), ("书", "書", "book"),
                               ("鞋", "鞋", "shoe")]:
        add(pairs, lesson2, {"Word": word, "Alt": alt, "Meaning": meaning})
    return col, col.decks.id("Chinese")


def export(legacy, name):
    with tempfile.TemporaryDirectory() as tmp:
        col, deck = build(os.path.join(tmp, "collection.anki2"))
        col.export_anki_package(
            out_path=os.path.join(HERE, name),
            options=ExportAnkiPackageOptions(
                with_scheduling=True, with_deck_configs=False,
                with_media=False, legacy=legacy),
            limit=DeckIdLimit(deck))
        col.close()


export(False, "anki-modern.apkg")
export(True, "anki-legacy.apkg")
